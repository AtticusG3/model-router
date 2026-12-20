package router

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"model-router/internal/config"
)

// ModelStatus is one unique model id for /v1/models and /_router/status.
type ModelStatus struct {
	ID        string `json:"id"`
	Name      string `json:"name,omitempty"`
	Type      string `json:"type,omitempty"`   // always "model"
	Origin    string `json:"origin,omitempty"` // local | remote
	State     string `json:"state,omitempty"`
	Freshness string `json:"freshness,omitempty"` // fresh | stale when running locally
	VramMB    int64  `json:"vram_mb,omitempty"`
	APIType   string `json:"api_type,omitempty"`
	// Capabilities lists what the backend supports (vision, tools, ...).
	// Always published, including an empty list, so a model with no flags is
	// not mistaken for "unknown, inherit the others".
	Capabilities []string `json:"capabilities"`
	// CloneMode is a speech stanza's voice reference shape (ref_audio or
	// speaker_ref_b64), so a client can send a one-off clone the backend takes.
	CloneMode string `json:"clone_mode,omitempty"`
	// GPUs lists where running local instances sit, one entry per instance.
	GPUs []int `json:"gpus,omitempty"`
	// Family is the model's family and maker; nil when unknown.
	Family *Family `json:"family,omitempty"`
	// Info is the owner, parameter count and per-type detail; nil when unknown.
	Info *ModelInfo `json:"info,omitempty"`
	// Peers lists every configured peer that serves this id, in config order.
	Peers []PeerModelStatus `json:"peers,omitempty"`
	// Variant names the smaller launch running in place of the full model
	// (stanza variants); empty for the full model or when stopped.
	Variant string `json:"variant,omitempty"`
	// PathDefault marks the stanza a request lands on when it names no model,
	// so the UI can gate its mode controls on that stanza's capabilities (#200).
	PathDefault bool `json:"path_default,omitempty"`
}

// PeerModelStatus is one peer's copy of a catalog model.
type PeerModelStatus struct {
	Name     string `json:"name"`
	State    string `json:"state"` // loaded | available (advertised, not running) | stale
	GPUs     []int  `json:"gpus,omitempty"`
	InFlight int    `json:"in_flight,omitempty"`
	Slots    int    `json:"slots,omitempty"`
	LastSeen int64  `json:"last_seen,omitempty"` // unix seconds of the last telemetry received
}

// peerModelStatus reads one peer's state for model id from its cached
// telemetry. Stale telemetry says nothing about what is loaded now.
func peerModelStatus(p *config.Peer, id string, t *Telemetry, seen time.Time, fresh bool) PeerModelStatus {
	ps := PeerModelStatus{Name: p.Name, State: "available"}
	if !seen.IsZero() {
		ps.LastSeen = seen.Unix()
	}
	if p.Kind == "openai" {
		return ps // no telemetry to read; routable whenever configured
	}
	if !fresh {
		ps.State = "stale"
		return ps
	}
	for _, lm := range t.LoadedModels {
		if lm.ID != id {
			continue
		}
		ps.State = "loaded"
		gpus := lm.GPUs
		if len(gpus) == 0 && lm.GPU >= 0 {
			gpus = []int{lm.GPU} // older peers send only the first GPU
		}
		for _, g := range gpus {
			if !slices.Contains(ps.GPUs, g) {
				ps.GPUs = append(ps.GPUs, g)
			}
		}
		ps.InFlight += lm.InFlight
		ps.Slots += max(lm.Slots, 1) // as peerSlotInfo: no slot count means one
	}
	return ps
}

// publishedCaps returns caps for a catalog row. A nil slice becomes an empty
// one so JSON encodes [] rather than null.
func publishedCaps(c []string) []string {
	if c == nil {
		return []string{}
	}
	return c
}

// LocalModelStatuses lists unique mesh models (local + reachable remotes).
func (r *Router) LocalModelStatuses() []ModelStatus {
	return r.catalogStatuses()
}

// AllModelStatuses is the operator catalog; same unique mesh list as /v1/models.
func (r *Router) AllModelStatuses() []ModelStatus {
	return r.catalogStatuses()
}

func (r *Router) catalogStatuses() []ModelStatus {
	var out []ModelStatus
	seen := map[string]bool{}
	now := time.Now()
	cfg := r.cfg()
	for _, id := range cfg.StanzaIDs() {
		s := cfg.Stanza(id)
		var insts []*Managed
		r.mu.Lock()
		for n := 0; n < s.InstanceCount(); n++ {
			if m := r.managed[instanceKey(id, n)]; m != nil {
				insts = append(insts, m)
			}
		}
		r.mu.Unlock()
		// The model reads as running if any instance is, and fresh if any
		// running instance is.
		st := ProcessState(StateStopped)
		freshness := ""
		var gpus []int
		for _, m := range insts {
			ms := m.State()
			if ms != StateRunning {
				if st != StateRunning {
					st = ms
				}
				continue
			}
			st = StateRunning
			if g := m.gpuIndex(); g >= 0 {
				gpus = append(gpus, g) // a CPU stanza has no card, so "gpu: none"
			}
			if !m.IsStale(now) {
				freshness = "fresh"
			} else if freshness == "" {
				freshness = "stale"
			}
		}
		fam, info := r.catalogInfo(id, s)
		out = append(out, ModelStatus{
			ID: id, Name: s.Name, Type: "model", Origin: "local",
			State: string(st), Freshness: freshness, VramMB: r.launchStanza(id, s).VramMB, APIType: s.APIType,
			Variant:      r.runningVariant(id),
			Capabilities: publishedCaps(s.Capabilities), CloneMode: s.CloneMode, GPUs: gpus, Family: fam, Info: info,
			PathDefault: s.Match.PathDefault,
		})
		seen[id] = true
		for _, a := range s.Aliases {
			seen[a] = true
		}
	}
	onPeers := map[string][]PeerModelStatus{}
	for _, p := range r.PeerList() {
		t, lastSeen, fresh := r.peers.Entry(p.Name)
		for _, m := range r.peerModels(p) {
			onPeers[m] = append(onPeers[m], peerModelStatus(p, m, t, lastSeen, fresh))
			// Only a routable peer adds a row of its own.
			if seen[m] || (p.Kind != "openai" && !fresh) {
				continue
			}
			seen[m] = true
			// A remote id has no stanza here; the peer's advertised hf_repo fills it in.
			fam, info := r.catalogInfo(m, remoteStanza(t, m))
			out = append(out, ModelStatus{ID: m, Type: "model", Origin: "remote", State: "available", Capabilities: publishedCaps(nil), Family: fam, Info: info})
		}
	}
	for i := range out {
		out[i].Peers = onPeers[out[i].ID]
	}
	return out
}

// TelemetrySnapshot assembles this node's telemetry for peers: live nvidia-smi
// free VRAM, projected free if stale models were evicted, and each loaded
// model marked fresh or stale.
func (r *Router) TelemetrySnapshot() *Telemetry {
	gpus := r.ledger.GPUs()
	now := time.Now()
	staleByGPU := map[int]int64{}
	idleByGPU := map[int]int64{}
	r.mu.Lock()
	type running struct {
		id       string
		m        *Managed
		inFlight int
	}
	var live []running
	for id, m := range r.managed {
		live = append(live, running{id: id, m: m, inFlight: r.occupancy[id]})
	}
	r.mu.Unlock()
	cfg := r.cfg()
	models := map[string]*ImagePipelineInfo{}
	for i := range cfg.Stanzas {
		s := &cfg.Stanzas[i]
		if s.ImagePipeline != nil && s.Shared() {
			models[s.ModelID] = &ImagePipelineInfo{Caption: s.ImagePipeline.Caption}
		}
	}
	var loaded []LoadedModel
	for _, item := range live {
		if item.m.State() != StateRunning {
			continue
		}
		gpu := item.m.gpuIndex()
		vram := r.modelVram(item.id)
		freshness := "fresh"
		if item.m.IsStale(now) {
			freshness = "stale"
			if gpu >= 0 {
				staleByGPU[gpu] += vram
			}
		}
		if gpu >= 0 && item.inFlight == 0 {
			idleByGPU[gpu] += vram
		}
		slots := 1
		var gpus []int
		if gpu >= 0 {
			gpus = []int{gpu}
		}
		s := r.stanzaOf(item.id)
		if s != nil {
			slots = s.SlotCount()
			if splitPlacement(s) {
				gpus = stanzaGPUs(s)
			}
		}
		// An unshared model still counts toward the free figures above, but
		// peers are not told it runs here.
		if s != nil && !s.Shared() {
			continue
		}
		lm := LoadedModel{
			ID: instanceModel(item.id), Freshness: freshness, VramMB: vram, GPU: gpu, GPUs: gpus,
			Slots: slots, InFlight: item.inFlight,
		}
		if lm.ID != item.id {
			lm.Instance = item.id
		}
		loaded = append(loaded, lm)
	}
	// Every published free figure is after headroom, so peers never pick
	// this node for a load it must refuse.
	head := cfg.HeadroomMB
	for _, g := range gpus {
		stale := g.FreeMB + staleByGPU[g.Index]
		idle := g.FreeMB + idleByGPU[g.Index]
		if g.TotalMB > 0 {
			stale = min(stale, g.TotalMB)
			idle = min(idle, g.TotalMB)
		}
		g.FreeIfStaleEvictedMB = max(stale-head, 0)
		g.FreeIfIdleEvictedMB = max(idle-head, 0)
		g.FreeMB = max(g.FreeMB-head, 0)
	}
	t := &Telemetry{
		Node:         r.node,
		GPUs:         gpus,
		LoadedModels: loaded,
		Models:       models,
		Catalog:      r.localModelIDs(),
		HFRepos:      r.localHFRepos(),
		ModelMeta:    r.localModelMeta(),
		NodePaused:   r.PauseState().Node,
		Paused:       r.sharedPaused(),
		Timestamp:    now.Unix(),
	}
	if r.activity != nil {
		// Requests to an unshared model stay off the mesh too. InProgress and
		// Recent return fresh copies, so filtering them leaves the log (and the
		// local Activity API) with every row.
		unshared := func(model string) bool { s := r.stanzaOf(model); return s != nil && !s.Shared() }
		t.InProgress = slices.DeleteFunc(r.activity.InProgress(), func(e InProgressEntry) bool { return unshared(e.Model) })
		t.Recent = slices.DeleteFunc(r.activity.Recent(), func(e RecentEntry) bool { return unshared(e.Model) })
	}
	return t
}

// localModelIDs lists every shared local stanza id.
func (r *Router) localModelIDs() []string {
	cfg := r.cfg()
	out := make([]string, 0, len(cfg.Stanzas))
	for i := range cfg.Stanzas {
		if !cfg.Stanzas[i].Shared() {
			continue
		}
		out = append(out, cfg.Stanzas[i].ModelID)
	}
	return out
}

// BackendMetric is one running backend's /metrics scrape for the operator UI.
type BackendMetric struct {
	ID   string `json:"id"`
	Body string `json:"body"`
}

// BackendMetrics scrapes each running local backend's /metrics. llama.cpp
// stanzas that pass --metrics return Prometheus text; sd.cpp usually does not.
func (r *Router) BackendMetrics() []BackendMetric {
	r.mu.Lock()
	type run struct {
		id   string
		port int
	}
	var live []run
	for id, m := range r.managed {
		if m.State() == StateRunning && m.port > 0 {
			live = append(live, run{id: id, port: m.port})
		}
	}
	r.mu.Unlock()
	sort.Slice(live, func(i, j int) bool { return live[i].id < live[j].id })
	client := &http.Client{Timeout: 800 * time.Millisecond}
	out := make([]BackendMetric, 0, len(live))
	for _, item := range live {
		url := fmt.Sprintf("http://127.0.0.1:%d/metrics", item.port)
		resp, err := client.Get(url)
		if err != nil {
			out = append(out, BackendMetric{ID: item.id, Body: err.Error()})
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		text := strings.TrimSpace(string(body))
		if text == "" {
			text = fmt.Sprintf("HTTP %d (empty)", resp.StatusCode)
		}
		out = append(out, BackendMetric{ID: item.id, Body: text})
	}
	return out
}
