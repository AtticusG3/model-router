package router

import (
	"fmt"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Prometheus histogram buckets. Duration covers everything from a fast
// embedding call to a long non-streaming generation; TTFT only makes sense
// for streaming responses so it gets a tighter ladder.
var (
	durationBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30, 60, 120, 300}
	ttftBuckets     = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30}
)

// histogram is a fixed-bucket histogram with cumulative counts, which is the
// shape Prometheus expects for _bucket series. Counts are bumped at observe
// time so rendering stays a straight walk over the slices.
type histogram struct {
	counts []uint64
	sum    float64
	count  uint64
}

func newHistogram(n int) *histogram { return &histogram{counts: make([]uint64, n)} }

func (h *histogram) observe(bounds []float64, v float64) {
	for i := range bounds {
		if v <= bounds[i] {
			h.counts[i]++
		}
	}
	h.sum += v
	h.count++
}

// modelMetrics is the per-model slice of the collector. One struct per model
// keeps label lookups cheap and cardinality bounded by the catalog size.
type modelMetrics struct {
	reqs       map[string]uint64 // status class (2xx, 4xx, …) -> count
	dur        *histogram
	ttft       *histogram
	prompt     uint64
	completion uint64
	cached     uint64 // prompt tokens served from the prompt cache
	// Prefill (pp) and decode (tg) phase totals, from upstream timings. Only
	// requests that report a phase duration count, so tokens/seconds is the
	// engine's real pp or tg speed.
	prefillTokens  uint64
	prefillSeconds float64
	decodeTokens   uint64
	decodeSeconds  float64
}

// Metrics collects request counters, latency histograms, and token totals for
// the Prometheus exposition on /metrics. It is deliberately dependency-free:
// the router ships as a single static binary and this is a few hundred lines
// of text formatting instead of a client library and its transitive deps.
//
// Everything is safe for concurrent use. Observe is called from the request
// completion path; Render is called by the /metrics handler.
type Metrics struct {
	start    time.Time
	mu       sync.Mutex
	models   map[string]*modelMetrics
	media    map[string]*mediaTotals // api_type -> media row totals
	inflight int64                   // atomic: requests currently being proxied
	sessions map[string]int          // model -> open realtime sessions
}

// mediaTotals counts the media rows of one api_type and their media seconds.
type mediaTotals struct {
	count   uint64
	seconds float64
}

// NewMetrics returns an empty collector stamped with the process start time.
func NewMetrics() *Metrics {
	return &Metrics{start: time.Now(), models: map[string]*modelMetrics{}}
}

// IncInflight and DecInflight track requests currently in flight. They are
// atomic because they run outside the model lock on the hot path. A nil
// receiver is a no-op so a partially-built Router in a test cannot panic.
func (m *Metrics) IncInflight() {
	if m == nil {
		return
	}
	atomic.AddInt64(&m.inflight, 1)
}

func (m *Metrics) DecInflight() {
	if m == nil {
		return
	}
	atomic.AddInt64(&m.inflight, -1)
}

// AddRealtimeSession moves the open realtime session count for model by d.
// A model stays listed at 0 once its sessions close, so the gauge falls.
func (m *Metrics) AddRealtimeSession(model string, d int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessions == nil {
		m.sessions = map[string]int{}
	}
	m.sessions[model] += d
}

// Inflight reports the current in-flight request count.
func (m *Metrics) Inflight() int64 {
	if m == nil {
		return 0
	}
	return atomic.LoadInt64(&m.inflight)
}

// statusClass buckets an HTTP status into the small label set used on the
// requests counter. Keeping this coarse avoids cardinality blow-ups while
// still letting an operator separate client errors from server errors.
func statusClass(code int) string {
	switch {
	case code >= 500:
		return "5xx"
	case code >= 400:
		return "4xx"
	case code >= 300:
		return "3xx"
	case code >= 200:
		return "2xx"
	default:
		return "other"
	}
}

// Observe records one completed proxied request. A zero or empty model id is
// folded into "unknown" so the series still exists rather than vanishing.
func (m *Metrics) Observe(e ActivityEntry) {
	if m == nil {
		return
	}
	key := e.Model
	if key == "" {
		key = "unknown"
	}
	durSec := float64(e.DurationMs) / 1000
	if durSec < 0 {
		durSec = 0
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	mm := m.models[key]
	if mm == nil {
		mm = &modelMetrics{
			reqs: map[string]uint64{},
			dur:  newHistogram(len(durationBuckets)),
			ttft: newHistogram(len(ttftBuckets)),
		}
		m.models[key] = mm
	}
	mm.reqs[statusClass(e.Status)]++
	mm.dur.observe(durationBuckets, durSec)
	if e.Tokens.PromptTokens > 0 {
		mm.prompt += uint64(e.Tokens.PromptTokens)
	}
	if e.Tokens.CompletionTokens > 0 {
		mm.completion += uint64(e.Tokens.CompletionTokens)
	}
	if c := e.Tokens.CachedTokens; c > 0 {
		mm.cached += uint64(c)
	}
	if n, sec := prefillPhase(e.Tokens); n > 0 && sec > 0 {
		mm.prefillTokens += uint64(n)
		mm.prefillSeconds += sec
	}
	if n, sec := decodePhase(e.Tokens); n > 0 && sec > 0 {
		mm.decodeTokens += uint64(n)
		mm.decodeSeconds += sec
	}
	if e.TTFTMs > 0 {
		mm.ttft.observe(ttftBuckets, float64(e.TTFTMs)/1000)
	}
	// A voice library change is not an api_type, so it stays out of these.
	if e.Media != nil && e.Media.Kind != voiceAdminKind {
		if m.media == nil {
			m.media = map[string]*mediaTotals{}
		}
		mt := m.media[e.Media.Kind]
		if mt == nil {
			mt = &mediaTotals{}
			m.media[e.Media.Kind] = mt
		}
		mt.count++
		mt.seconds += e.Media.Seconds
	}
}

// prefillPhase returns the prompt tokens the engine evaluated and the prefill
// seconds. timings.prompt_n already excludes cache hits; without it the
// cached count is taken off usage.prompt_tokens.
func prefillPhase(t TokenStats) (int, float64) {
	if t.PromptMs <= 0 {
		return 0, 0
	}
	n := t.PromptEvalTokens
	if n == 0 {
		n = t.PromptTokens - t.CachedTokens
	}
	if n <= 0 {
		return 0, 0
	}
	return n, t.PromptMs / 1000
}

// decodePhase returns generated tokens and decode seconds, from
// timings.predicted_ms or, failing that, predicted_per_second.
func decodePhase(t TokenStats) (int, float64) {
	if t.CompletionTokens <= 0 {
		return 0, 0
	}
	if t.PredictedMs > 0 {
		return t.CompletionTokens, t.PredictedMs / 1000
	}
	if t.TokensPerSecond > 0 {
		return t.CompletionTokens, float64(t.CompletionTokens) / t.TokensPerSecond
	}
	return 0, 0
}

// Render writes the collector in Prometheus text exposition format (0.0.4).
// Output is sorted so repeated scrapes diff cleanly.
func (m *Metrics) Render(node string) string {
	var sb strings.Builder
	if m == nil {
		return ""
	}

	fmt.Fprintf(&sb, "# HELP model_router_build_info Build metadata for this router process.\n")
	fmt.Fprintf(&sb, "# TYPE model_router_build_info gauge\n")
	fmt.Fprintf(&sb, "model_router_build_info{node=%q,go_version=%q} 1\n", node, runtime.Version())

	fmt.Fprintf(&sb, "# HELP model_router_uptime_seconds Seconds since this process started.\n")
	fmt.Fprintf(&sb, "# TYPE model_router_uptime_seconds gauge\n")
	fmt.Fprintf(&sb, "model_router_uptime_seconds{node=%q} %.1f\n", node, time.Since(m.start).Seconds())

	fmt.Fprintf(&sb, "# HELP model_router_inflight_requests Requests currently being proxied.\n")
	fmt.Fprintf(&sb, "# TYPE model_router_inflight_requests gauge\n")
	fmt.Fprintf(&sb, "model_router_inflight_requests{node=%q} %d\n", node, atomic.LoadInt64(&m.inflight))

	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.sessions) > 0 {
		fmt.Fprintf(&sb, "# HELP model_router_realtime_sessions Open realtime websocket sessions by model.\n")
		fmt.Fprintf(&sb, "# TYPE model_router_realtime_sessions gauge\n")
		models := make([]string, 0, len(m.sessions))
		for k := range m.sessions {
			models = append(models, k)
		}
		sort.Strings(models)
		for _, k := range models {
			fmt.Fprintf(&sb, "model_router_realtime_sessions{model=%q} %d\n", k, m.sessions[k])
		}
	}

	keys := make([]string, 0, len(m.models))
	for k := range m.models {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	if len(keys) > 0 {
		fmt.Fprintf(&sb, "# HELP model_router_requests_total Proxied requests by model and status class.\n")
		fmt.Fprintf(&sb, "# TYPE model_router_requests_total counter\n")
		for _, k := range keys {
			mm := m.models[k]
			classes := make([]string, 0, len(mm.reqs))
			for c := range mm.reqs {
				classes = append(classes, c)
			}
			sort.Strings(classes)
			for _, c := range classes {
				fmt.Fprintf(&sb, "model_router_requests_total{model=%q,status=%q} %d\n", k, c, mm.reqs[c])
			}
		}

		fmt.Fprintf(&sb, "# HELP model_router_request_duration_seconds End-to-end proxied request duration.\n")
		fmt.Fprintf(&sb, "# TYPE model_router_request_duration_seconds histogram\n")
		for _, k := range keys {
			mm := m.models[k]
			if mm.dur.count == 0 {
				continue
			}
			for i, b := range durationBuckets {
				fmt.Fprintf(&sb, "model_router_request_duration_seconds_bucket{model=%q,le=%q} %d\n", k, formatBound(b), mm.dur.counts[i])
			}
			fmt.Fprintf(&sb, "model_router_request_duration_seconds_bucket{model=%q,le=\"+Inf\"} %d\n", k, mm.dur.count)
			fmt.Fprintf(&sb, "model_router_request_duration_seconds_sum{model=%q} %.3f\n", k, mm.dur.sum)
			fmt.Fprintf(&sb, "model_router_request_duration_seconds_count{model=%q} %d\n", k, mm.dur.count)
		}

		fmt.Fprintf(&sb, "# HELP model_router_request_ttft_seconds Time to first generated token on streaming responses.\n")
		fmt.Fprintf(&sb, "# TYPE model_router_request_ttft_seconds histogram\n")
		for _, k := range keys {
			mm := m.models[k]
			if mm.ttft.count == 0 {
				continue
			}
			for i, b := range ttftBuckets {
				fmt.Fprintf(&sb, "model_router_request_ttft_seconds_bucket{model=%q,le=%q} %d\n", k, formatBound(b), mm.ttft.counts[i])
			}
			fmt.Fprintf(&sb, "model_router_request_ttft_seconds_bucket{model=%q,le=\"+Inf\"} %d\n", k, mm.ttft.count)
			fmt.Fprintf(&sb, "model_router_request_ttft_seconds_sum{model=%q} %.3f\n", k, mm.ttft.sum)
			fmt.Fprintf(&sb, "model_router_request_ttft_seconds_count{model=%q} %d\n", k, mm.ttft.count)
		}

		fmt.Fprintf(&sb, "# HELP model_router_tokens_total Tokens reported by the upstream, by kind.\n")
		fmt.Fprintf(&sb, "# TYPE model_router_tokens_total counter\n")
		for _, k := range keys {
			mm := m.models[k]
			if mm.prompt > 0 {
				fmt.Fprintf(&sb, "model_router_tokens_total{model=%q,kind=\"prompt\"} %d\n", k, mm.prompt)
			}
			if mm.completion > 0 {
				fmt.Fprintf(&sb, "model_router_tokens_total{model=%q,kind=\"completion\"} %d\n", k, mm.completion)
			}
			if mm.cached > 0 {
				fmt.Fprintf(&sb, "model_router_tokens_total{model=%q,kind=\"cached\"} %d\n", k, mm.cached)
			}
		}
	}

	// Phase series: HELP/TYPE are always written so a scraper can tell this
	// build apart from one without them, even before the first timed request.
	fmt.Fprintf(&sb, "# HELP model_router_phase_tokens_total Tokens processed per phase (prefill excludes prompt cache hits), from upstream timings.\n")
	fmt.Fprintf(&sb, "# TYPE model_router_phase_tokens_total counter\n")
	for _, k := range keys {
		mm := m.models[k]
		if mm.prefillTokens > 0 {
			fmt.Fprintf(&sb, "model_router_phase_tokens_total{model=%q,phase=\"prefill\"} %d\n", k, mm.prefillTokens)
		}
		if mm.decodeTokens > 0 {
			fmt.Fprintf(&sb, "model_router_phase_tokens_total{model=%q,phase=\"decode\"} %d\n", k, mm.decodeTokens)
		}
	}
	fmt.Fprintf(&sb, "# HELP model_router_phase_seconds_total Seconds spent per phase, from upstream timings.\n")
	fmt.Fprintf(&sb, "# TYPE model_router_phase_seconds_total counter\n")
	for _, k := range keys {
		mm := m.models[k]
		if mm.prefillTokens > 0 {
			fmt.Fprintf(&sb, "model_router_phase_seconds_total{model=%q,phase=\"prefill\"} %.3f\n", k, mm.prefillSeconds)
		}
		if mm.decodeTokens > 0 {
			fmt.Fprintf(&sb, "model_router_phase_seconds_total{model=%q,phase=\"decode\"} %.3f\n", k, mm.decodeSeconds)
		}
	}

	if len(m.media) > 0 {
		types := make([]string, 0, len(m.media))
		for t := range m.media {
			types = append(types, t)
		}
		sort.Strings(types)
		fmt.Fprintf(&sb, "# HELP model_router_media_requests_total Audio, video and realtime requests by api_type.\n")
		fmt.Fprintf(&sb, "# TYPE model_router_media_requests_total counter\n")
		for _, t := range types {
			fmt.Fprintf(&sb, "model_router_media_requests_total{api_type=%q} %d\n", t, m.media[t].count)
		}
		fmt.Fprintf(&sb, "# HELP model_router_media_seconds_total Media seconds by api_type: speech out, transcribed audio in, requested job length, realtime session length.\n")
		fmt.Fprintf(&sb, "# TYPE model_router_media_seconds_total counter\n")
		for _, t := range types {
			fmt.Fprintf(&sb, "model_router_media_seconds_total{api_type=%q} %.3f\n", t, m.media[t].seconds)
		}
	}

	return sb.String()
}

// formatBound renders a bucket boundary the way Prometheus expects: no
// trailing zeros, no exponent for the ranges used here.
func formatBound(b float64) string {
	return strconv.FormatFloat(b, 'g', -1, 64)
}

// backendSeries are the llama.cpp series the Performance page shows, keyed by
// the exposition name; the value is the short key sent to the UI.
var backendSeries = map[string]string{
	"llamacpp:prompt_tokens_seconds":    "prompt_tps",
	"llamacpp:predicted_tokens_seconds": "gen_tps",
	"llamacpp:kv_cache_usage_ratio":     "kv_cache_ratio",
	"llamacpp:requests_processing":      "processing",
	"llamacpp:requests_deferred":        "deferred",
}

// BackendSummary is the handful of upstream series worth charting for one
// running backend. Series is empty when the backend serves no metrics.
type BackendSummary struct {
	ID     string             `json:"id"`
	Series map[string]float64 `json:"series"`
}

// summariseBackendMetrics picks the backendSeries out of a Prometheus text
// body. Anything else, including a scrape error message, is ignored.
func summariseBackendMetrics(body string) map[string]float64 {
	out := map[string]float64{}
	for _, line := range strings.Split(body, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || strings.HasPrefix(f[0], "#") {
			continue
		}
		key, ok := backendSeries[f[0]]
		if !ok {
			continue
		}
		if v, err := strconv.ParseFloat(f[1], 64); err == nil {
			out[key] = v
		}
	}
	return out
}

// BackendSummaries scrapes the running backends and reduces each to its summary.
func (r *Router) BackendSummaries() []BackendSummary {
	scraped := r.BackendMetrics()
	out := make([]BackendSummary, 0, len(scraped))
	for _, b := range scraped {
		out = append(out, BackendSummary{ID: b.ID, Series: summariseBackendMetrics(b.Body)})
	}
	return out
}

func handleMetrics(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		var sb strings.Builder
		fmt.Fprintf(&sb, "# HELP model_router_up 1 if this process is serving\n")
		fmt.Fprintf(&sb, "# TYPE model_router_up gauge\n")
		fmt.Fprintf(&sb, "model_router_up{node=%q} 1\n", r.node)

		ps := r.PauseState()
		fmt.Fprintf(&sb, "# HELP model_router_paused 1 if an operator paused the node (model=\"\") or a model\n")
		fmt.Fprintf(&sb, "# TYPE model_router_paused gauge\n")
		fmt.Fprintf(&sb, "model_router_paused{node=%q,model=\"\"} %d\n", r.node, map[bool]int{true: 1}[ps.Node])
		for _, id := range ps.Models {
			fmt.Fprintf(&sb, "model_router_paused{node=%q,model=%q} 1\n", r.node, id)
		}

		fmt.Fprintf(&sb, "# HELP model_router_model_running 1 if the local backend is running\n")
		fmt.Fprintf(&sb, "# TYPE model_router_model_running gauge\n")
		fmt.Fprintf(&sb, "# HELP model_router_model_vram_mb stanza reservation in MB\n")
		fmt.Fprintf(&sb, "# TYPE model_router_model_vram_mb gauge\n")
		for _, ms := range r.LocalModelStatuses() {
			if ms.Origin != "local" {
				continue
			}
			running := 0
			if ms.State == string(StateRunning) {
				running = 1
			}
			fmt.Fprintf(&sb, "model_router_model_running{model=%q} %d\n", ms.ID, running)
			fmt.Fprintf(&sb, "model_router_model_vram_mb{model=%q} %d\n", ms.ID, ms.VramMB)
		}

		fmt.Fprintf(&sb, "# HELP model_router_jobs_running async jobs holding a model loaded\n")
		fmt.Fprintf(&sb, "# TYPE model_router_jobs_running gauge\n")
		jobs := r.RunningJobs()
		for _, id := range slices.Sorted(maps.Keys(jobs)) {
			fmt.Fprintf(&sb, "model_router_jobs_running{model=%q} %d\n", id, jobs[id])
		}

		snap := r.TelemetrySnapshot()
		fmt.Fprintf(&sb, "# HELP model_router_gpu_free_mb live nvidia-smi free VRAM\n")
		fmt.Fprintf(&sb, "# TYPE model_router_gpu_free_mb gauge\n")
		fmt.Fprintf(&sb, "# HELP model_router_gpu_total_mb GPU memory total\n")
		fmt.Fprintf(&sb, "# TYPE model_router_gpu_total_mb gauge\n")
		fmt.Fprintf(&sb, "# HELP model_router_gpu_free_if_stale_evicted_mb free plus stale-model reservations\n")
		fmt.Fprintf(&sb, "# TYPE model_router_gpu_free_if_stale_evicted_mb gauge\n")
		fmt.Fprintf(&sb, "# HELP model_router_gpu_free_if_idle_evicted_mb free plus all loaded-model reservations\n")
		fmt.Fprintf(&sb, "# TYPE model_router_gpu_free_if_idle_evicted_mb gauge\n")
		for _, g := range snap.GPUs {
			fmt.Fprintf(&sb, "model_router_gpu_free_mb{gpu=%d} %d\n", g.Index, g.FreeMB)
			fmt.Fprintf(&sb, "model_router_gpu_total_mb{gpu=%d} %d\n", g.Index, g.TotalMB)
			fmt.Fprintf(&sb, "model_router_gpu_free_if_stale_evicted_mb{gpu=%d} %d\n", g.Index, g.FreeIfStaleEvictedMB)
			fmt.Fprintf(&sb, "model_router_gpu_free_if_idle_evicted_mb{gpu=%d} %d\n", g.Index, g.FreeIfIdleEvictedMB)
		}

		fmt.Fprintf(&sb, "# HELP model_router_peer_fresh 1 if peer telemetry is within the stale window\n")
		fmt.Fprintf(&sb, "# TYPE model_router_peer_fresh gauge\n")
		for _, p := range r.PeerList() {
			if p.Kind != "router" {
				continue
			}
			fresh := 0
			if r.peers.Fresh(p.Name) {
				fresh = 1
			}
			fmt.Fprintf(&sb, "model_router_peer_fresh{peer=%q} %d\n", p.Name, fresh)
		}

		// Request counters, latency histograms and token totals. Kept in the
		// same hand-rolled exposition as the gauges above so the binary stays
		// dependency-free.
		if r.metrics != nil {
			sb.WriteString(r.metrics.Render(r.node))
		}
		if r.tracer != nil {
			exported, dropped, failures := r.tracer.Stats()
			fmt.Fprintf(&sb, "# HELP model_router_otel_spans_exported_total Spans accepted by the OTLP collector.\n")
			fmt.Fprintf(&sb, "# TYPE model_router_otel_spans_exported_total counter\n")
			fmt.Fprintf(&sb, "model_router_otel_spans_exported_total{node=%q} %d\n", r.node, exported)
			fmt.Fprintf(&sb, "# HELP model_router_otel_spans_dropped_total Spans dropped: queue full, collector down or erroring, or unsent at shutdown.\n")
			fmt.Fprintf(&sb, "# TYPE model_router_otel_spans_dropped_total counter\n")
			fmt.Fprintf(&sb, "model_router_otel_spans_dropped_total{node=%q} %d\n", r.node, dropped)
			fmt.Fprintf(&sb, "# HELP model_router_otel_export_failures_total OTLP export POSTs that failed.\n")
			fmt.Fprintf(&sb, "# TYPE model_router_otel_export_failures_total counter\n")
			fmt.Fprintf(&sb, "model_router_otel_export_failures_total{node=%q} %d\n", r.node, failures)
			fmt.Fprintf(&sb, "# HELP model_router_otel_queue_spans Spans waiting to be exported.\n")
			fmt.Fprintf(&sb, "# TYPE model_router_otel_queue_spans gauge\n")
			fmt.Fprintf(&sb, "model_router_otel_queue_spans{node=%q} %d\n", r.node, r.tracer.QueueLen())
		}

		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		fmt.Fprint(w, sb.String())
	}
}
