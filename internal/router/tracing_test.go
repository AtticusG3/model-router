package router

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"model-router/internal/config"
)

// otlpCollector is a fake OTLP/HTTP receiver that keeps every span's
// attributes flattened to Go values.
type otlpCollector struct {
	mu      sync.Mutex
	spans   []collectedSpan
	headers []http.Header
}

type collectedSpan struct {
	TraceID, SpanID, ParentSpanID, Name string
	Status                              int
	Attrs                               map[string]any
}

func (c *otlpCollector) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	var body struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					TraceID      string `json:"traceId"`
					SpanID       string `json:"spanId"`
					ParentSpanID string `json:"parentSpanId"`
					Name         string `json:"name"`
					Status       struct {
						Code int `json:"code"`
					} `json:"status"`
					Attributes []struct {
						Key   string                     `json:"key"`
						Value map[string]json.RawMessage `json:"value"`
					} `json:"attributes"`
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	raw, _ := io.ReadAll(req.Body)
	if err := json.Unmarshal(raw, &body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.headers = append(c.headers, req.Header.Clone())
	for _, rs := range body.ResourceSpans {
		for _, ss := range rs.ScopeSpans {
			for _, s := range ss.Spans {
				cs := collectedSpan{TraceID: s.TraceID, SpanID: s.SpanID, ParentSpanID: s.ParentSpanID,
					Name: s.Name, Status: s.Status.Code, Attrs: map[string]any{}}
				for _, a := range s.Attributes {
					for _, v := range a.Value {
						var x any
						_ = json.Unmarshal(v, &x)
						cs.Attrs[a.Key] = x
					}
				}
				c.spans = append(c.spans, cs)
			}
		}
	}
}

func (c *otlpCollector) all() []collectedSpan {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]collectedSpan(nil), c.spans...)
}

// traceRig is router-a with one router peer (digger) answering every
// proxied request with reply, and tracing pointed at collector.
type traceRig struct {
	r         *Router
	h         http.Handler
	peerReqs  chan http.Header
	collector *otlpCollector
	coll      *httptest.Server
}

func newTraceRig(t *testing.T, otel string, reply func(w http.ResponseWriter, req *http.Request), peerKind string) *traceRig {
	t.Helper()
	clearRouterOTelEnv(t)
	rig := &traceRig{peerReqs: make(chan http.Header, 16), collector: &otlpCollector{}}
	rig.coll = httptest.NewServer(rig.collector)
	t.Cleanup(rig.coll.Close)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/_router/load" {
			_, _ = w.Write([]byte(`{"status":"loaded"}`))
			return
		}
		_, _ = io.ReadAll(req.Body)
		rig.peerReqs <- req.Header.Clone()
		reply(w, req)
	}))
	t.Cleanup(peer.Close)

	cfg, err := config.Load("../../test/router-a.yaml")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if otel != "" {
		oc, err := config.Parse([]byte("stanzas: []\n" + strings.ReplaceAll(otel, "COLLECTOR", rig.coll.URL)))
		if err != nil {
			t.Fatalf("otel config: %v", err)
		}
		cfg.OTel = oc.OTel
	}
	p := cfg.Peer("digger")
	p.BaseURL = peer.URL
	if peerKind != "" {
		p.Kind = peerKind
	}
	logger := NewLogger(io.Discard, false)
	rig.r = New(cfg, logger, "router-a")
	rig.r.StartTracing(cfg.OTel)
	rig.h = NewHandler(rig.r, logger)
	return rig
}

func clearRouterOTelEnv(t *testing.T) {
	for _, k := range []string{config.EnvOTLPEndpoint, config.EnvOTLPTracesEndpoint, config.EnvOTLPHeaders,
		config.EnvOTLPTracesHeaders, config.EnvOTelServiceName, config.EnvOTelSDKDisabled} {
		t.Setenv(k, "")
	}
}

func (rig *traceRig) do(t *testing.T, body string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	rig.h.ServeHTTP(rec, req)
	return rec
}

// flush stops the exporter so every queued span has reached the collector.
func (rig *traceRig) flush(t *testing.T) []collectedSpan {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rig.r.StopTracing(ctx)
	return rig.collector.all()
}

const otelOn = "otel:\n  enabled: true\n  traces_endpoint: COLLECTOR/v1/traces\n  flush_interval_seconds: 1\n  headers: {Authorization: Basic c2VjcmV0LWtleQ==}\n"

func jsonReply(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"id":"c1","model":"remote-model-q4","choices":[{"message":{"content":"pong reply"}}],"usage":{"prompt_tokens":11,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":3}},"timings":{"prompt_ms":40}}`))
}

func sseReply(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	fl := w.(http.Flusher)
	for _, ev := range []string{
		`{"model":"remote-model-q4","choices":[{"delta":{"content":"str"}}]}`,
		`{"model":"remote-model-q4","choices":[{"delta":{"content":"eamed"}}]}`,
		`{"model":"remote-model-q4","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":2}}`,
	} {
		_, _ = w.Write([]byte("data: " + ev + "\n\n"))
		fl.Flush()
		time.Sleep(5 * time.Millisecond)
	}
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
}

const traceChatBody = `{"model":"digger/remote-model","messages":[{"role":"user","content":"secret prompt text"}]}`

func TestTraceOffExportsNothingAndAddsNoHeaders(t *testing.T) {
	rig := newTraceRig(t, "", jsonReply, "")
	if rig.r.Tracer() != nil {
		t.Fatal("tracer running with no otel config")
	}
	if rec := rig.do(t, traceChatBody, nil); rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	h := <-rig.peerReqs
	if h.Get("Traceparent") != "" || h.Get(headerTraced) != "" {
		t.Fatalf("tracing headers sent while off: %v", h)
	}
	if len(rig.flush(t)) != 0 {
		t.Fatal("spans exported while off")
	}
	mrec := httptest.NewRecorder()
	rig.h.ServeHTTP(mrec, httptest.NewRequest("GET", "/metrics", nil))
	if strings.Contains(mrec.Body.String(), "model_router_otel_") {
		t.Fatal("otel metrics rendered while off")
	}
}

func TestTraceNonStreamingSpan(t *testing.T) {
	rig := newTraceRig(t, otelOn, jsonReply, "")
	if rec := rig.do(t, traceChatBody, nil); rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	peerHdr := <-rig.peerReqs
	spans := rig.flush(t)
	if len(spans) != 1 {
		t.Fatalf("spans = %d, want 1", len(spans))
	}
	s := spans[0]
	want := map[string]any{
		"gen_ai.operation.name":     "chat",
		"gen_ai.request.model":      "remote-model",
		"gen_ai.response.model":     "remote-model-q4",
		"gen_ai.usage.input_tokens": "11", "gen_ai.usage.output_tokens": "5",
		"gen_ai.usage.cache_read.input_tokens": "3",
		"model_router.target":                  "digger",
		"http.response.status_code":            "200",
		"langfuse.observation.type":            "generation",
		"model_router.ttft_ms":                 "40",
		"model_router.streaming":               false,
	}
	for k, v := range want {
		if s.Attrs[k] != v {
			t.Errorf("%s = %#v, want %#v", k, s.Attrs[k], v)
		}
	}
	if s.Status != 1 {
		t.Errorf("status code = %d, want OK", s.Status)
	}
	if _, ok := s.Attrs["langfuse.observation.input"]; ok {
		t.Error("prompt exported with capture_content off")
	}
	if _, ok := s.Attrs["langfuse.observation.output"]; ok {
		t.Error("completion exported with capture_content off")
	}
	// The forward carries this span as parent and tells the peer not to export.
	if tp := peerHdr.Get("Traceparent"); tp != "00-"+s.TraceID+"-"+s.SpanID+"-01" {
		t.Errorf("forwarded traceparent = %q, span %s/%s", tp, s.TraceID, s.SpanID)
	}
	if peerHdr.Get(headerTraced) != "1" {
		t.Error("router peer forward lacks the traced marker")
	}
	// The export auth header reached the collector and nowhere else.
	if got := rig.collector.headers[0].Get("Authorization"); got != "Basic c2VjcmV0LWtleQ==" {
		t.Errorf("collector auth = %q", got)
	}
	raw, _ := json.Marshal(spans)
	if strings.Contains(string(raw), "c2VjcmV0LWtleQ") {
		t.Error("export auth header leaked into span attributes")
	}

	mrec := httptest.NewRecorder()
	rig.h.ServeHTTP(mrec, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(mrec.Body.String(), `model_router_otel_spans_exported_total{node="router-a"} 1`) {
		t.Errorf("metrics missing export count:\n%s", grepLines(mrec.Body.String(), "otel"))
	}
}

func TestTraceStreamingSpanWithContent(t *testing.T) {
	rig := newTraceRig(t, otelOn+"  capture_content: true\n", sseReply, "")
	body := `{"model":"digger/remote-model","stream":true,"messages":[{"role":"user","content":"secret prompt text"}]}`
	if rec := rig.do(t, body, nil); rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	<-rig.peerReqs
	spans := rig.flush(t)
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	s := spans[0]
	if s.Attrs["model_router.streaming"] != true || s.Attrs["gen_ai.usage.output_tokens"] != "2" {
		t.Errorf("stream attrs: streaming=%v out=%v", s.Attrs["model_router.streaming"], s.Attrs["gen_ai.usage.output_tokens"])
	}
	if _, ok := s.Attrs["langfuse.observation.completion_start_time"]; !ok {
		t.Error("no completion_start_time on a streamed reply")
	}
	if in, _ := s.Attrs["langfuse.observation.input"].(string); !strings.Contains(in, "secret prompt text") {
		t.Errorf("input = %q", in)
	}
	if out := s.Attrs["langfuse.observation.output"]; out != "streamed" {
		t.Errorf("output = %#v, want joined deltas", out)
	}
}

func TestTraceSessionHeaderGroupsAndIsStripped(t *testing.T) {
	for _, kind := range []string{"router", "openai"} {
		t.Run(kind, func(t *testing.T) {
			rig := newTraceRig(t, otelOn, jsonReply, kind)
			hdr := map[string]string{headerLangfuseSessionID: "sess-42", headerLangfuseUserID: "kev", headerLangfuseTraceName: "nightly"}
			for i := 0; i < 2; i++ {
				if rec := rig.do(t, traceChatBody, hdr); rec.Code != 200 {
					t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
				}
				h := <-rig.peerReqs
				if kind == "openai" {
					for k := range h {
						if strings.HasPrefix(k, langfuseHeaderPrefix) || k == headerTraced {
							t.Errorf("router-only header %s reached an openai upstream", k)
						}
					}
				} else if h.Get(headerLangfuseSessionID) != "sess-42" {
					t.Error("router peer lost the session header")
				}
			}
			spans := rig.flush(t)
			if len(spans) != 2 {
				t.Fatalf("spans = %d, want 2", len(spans))
			}
			for _, s := range spans {
				if s.Attrs["langfuse.session.id"] != "sess-42" || s.Attrs["session.id"] != "sess-42" ||
					s.Attrs["langfuse.user.id"] != "kev" || s.Attrs["langfuse.trace.name"] != "nightly" {
					t.Errorf("grouping attrs = %v", s.Attrs)
				}
			}
			if spans[0].TraceID == spans[1].TraceID {
				t.Error("two requests share a trace id; the session groups them, not the trace")
			}
		})
	}
}

func TestTraceSessionFromBodyMetadata(t *testing.T) {
	rig := newTraceRig(t, otelOn, jsonReply, "")
	body := `{"model":"digger/remote-model","user":"u-9","metadata":{"session_id":"from-body"},"messages":[]}`
	rig.do(t, body, nil)
	<-rig.peerReqs
	s := rig.flush(t)[0]
	if s.Attrs["langfuse.session.id"] != "from-body" || s.Attrs["user.id"] != "u-9" {
		t.Errorf("attrs = %v", s.Attrs)
	}
}

func TestTraceIncomingTraceparentAndPeerDedupe(t *testing.T) {
	rig := newTraceRig(t, otelOn, jsonReply, "")
	parent := "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	rig.do(t, traceChatBody, map[string]string{"Traceparent": parent})
	<-rig.peerReqs
	// A request a peer already exports: this node must not export it again.
	// (A peer-proxied request is served locally, so it 503s here with no
	// matching local model, which is fine: the point is no span.)
	req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewBufferString(`{"model":"agents-a1","messages":[]}`))
	req.Header.Set("X-Model-Router-Peer", "digger")
	req.Header.Set(headerTraced, "1")
	sc := rig.r.startSpan(req, true)
	if sc != nil {
		t.Error("startSpan exported a request the sending peer already traces")
	}
	spans := rig.flush(t)
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	if spans[0].TraceID != "0af7651916cd43dd8448eb211c80319c" || spans[0].ParentSpanID != "b7ad6b7169203331" {
		t.Errorf("did not join the client trace: %+v", spans[0])
	}
}

func TestTraceUpstreamErrorMarksSpan(t *testing.T) {
	rig := newTraceRig(t, otelOn, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}, "")
	rig.do(t, traceChatBody, nil)
	<-rig.peerReqs
	s := rig.flush(t)[0]
	if s.Status != 2 || s.Attrs["langfuse.observation.level"] != "ERROR" {
		t.Errorf("error span: status=%d attrs=%v", s.Status, s.Attrs)
	}
}

func TestTraceCollectorDownDoesNotHurtRequests(t *testing.T) {
	// A collector that accepts and never answers.
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(hang.Close)
	otel := "otel:\n  enabled: true\n  traces_endpoint: " + hang.URL + "\n  queue_size: 2\n  batch_size: 1\n  export_timeout_seconds: 1\n"
	rig := newTraceRig(t, otel, jsonReply, "")

	base := newTraceRig(t, "", jsonReply, "")
	timeIt := func(rg *traceRig) time.Duration {
		start := time.Now()
		for i := 0; i < 20; i++ {
			if rec := rg.do(t, traceChatBody, nil); rec.Code != 200 {
				t.Fatalf("request failed with the collector down: %d", rec.Code)
			}
			<-rg.peerReqs
		}
		return time.Since(start)
	}
	off, on := timeIt(base), timeIt(rig)
	if on > off+500*time.Millisecond {
		t.Errorf("20 requests took %v with the collector hung vs %v with tracing off", on, off)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rig.r.StopTracing(ctx)
	if _, dropped, _ := rig.r.Tracer().Stats(); dropped == 0 {
		t.Error("no dropped spans counted with the collector hung and a 2-span queue")
	}
}

func TestOperationFor(t *testing.T) {
	cases := map[string]string{
		"/v1/chat/completions": "chat", "/v1/completions": "text_completion", "/v1/embeddings": "embeddings",
		"/v1/rerank": "rerank", "/v1/images/generations": "image_generation", "/v1/audio/speech": "audio_generation",
		"/v1/audio/transcriptions": "transcription", "/v1/messages": "chat", "/v1/systemone": "decision",
	}
	for p, want := range cases {
		if op, _ := operationFor(p); op != want {
			t.Errorf("%s -> %s, want %s", p, op, want)
		}
	}
}

func grepLines(s, sub string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
