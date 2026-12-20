package router

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"model-router/internal/config"
)

// metaBackend is a fake llama.cpp-style backend: it records each request body
// by path and answers /props with the n_ctx it was given (0 = no /props).
type metaBackend struct {
	*httptest.Server
	mu     sync.Mutex
	bodies map[string][][]byte
	props  int // /props requests seen
}

func (b *metaBackend) propsCalls() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.props
}

func newMetaBackend(t *testing.T, nCtx int) *metaBackend {
	t.Helper()
	b := &metaBackend{bodies: map[string][][]byte{}}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/health":
			return
		case "/props":
			b.mu.Lock()
			b.props++
			b.mu.Unlock()
			if nCtx == 0 {
				http.NotFound(w, req)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"default_generation_settings":{"n_ctx":%d,"params":{"temperature":1.0}},"total_slots":1,"modalities":{"vision":false}}`, nCtx)
			return
		}
		raw, _ := io.ReadAll(req.Body)
		b.mu.Lock()
		b.bodies[req.URL.Path] = append(b.bodies[req.URL.Path], raw)
		b.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"x","object":"chat.completion","choices":[]}`))
	}))
	t.Cleanup(b.Close)
	return b
}

func (b *metaBackend) last(t *testing.T, path string) []byte {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	got := b.bodies[path]
	if len(got) == 0 {
		t.Fatalf("backend saw no request on %s", path)
	}
	return got[len(got)-1]
}

// metaRouter is one chat stanza "m" pointed at backend, plus extra YAML lines
// (already indented for the stanza).
func metaRouter(t *testing.T, backendURL, extra string) (*Router, http.Handler) {
	t.Helper()
	return metaRouterWith(t, backendURL, "", extra)
}

// metaRouterWith is metaRouter with extra top-level YAML (top) as well as
// extra stanza lines.
func metaRouterWith(t *testing.T, backendURL, top, extra string) (*Router, http.Handler) {
	t.Helper()
	u, err := url.Parse(backendURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse([]byte(fmt.Sprintf(`
start_port: 5900
admit_timeout_seconds: 2
%sstanzas:
  - model_id: m
    command: "fake --port {port}"
    vram_mb: 0
    device: cpu
    health_check: /health
    spin_up_seconds: 5
    port: %s
%s`, top, u.Port(), extra)))
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	r := New(cfg, NewLogger(io.Discard, false), "test")
	r.spawn = func(string, []string) (Proc, error) { return newFakeProc(), nil }
	t.Cleanup(func() { _ = r.Unload("m") })
	return r, NewHandler(r, NewLogger(io.Discard, false))
}

func postJSON(h http.Handler, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeObj(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("backend body is not a JSON object: %v\n%s", err, raw)
	}
	return m
}

// A default fills a field the request left out; a field the client set, even
// to null, is never touched.
func TestSamplingDefaultsSetIfAbsent(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, "    sampling_defaults: {temperature: 0.6, top_p: 0.95, top_k: 20}\n")
	rec := postJSON(h, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"hi"}],"temperature":1.2,"top_p":null}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	raw := b.last(t, "/v1/chat/completions")
	// Count keys on the wire: a JSON decoder keeps the last of a duplicate
	// key, so a second "temperature" would hide in a decoded map, but
	// llama.cpp's parser and others may read the first.
	for _, k := range []string{"temperature", "top_p", "top_k"} {
		if n := bytes.Count(raw, []byte(`"`+k+`"`)); n != 1 {
			t.Errorf("%s appears %d times in %s, want once", k, n, raw)
		}
	}
	got := decodeObj(t, raw)
	if got["temperature"] != 1.2 {
		t.Errorf("temperature = %v, want the client's 1.2", got["temperature"])
	}
	if v, ok := got["top_p"]; !ok || v != nil {
		t.Errorf("top_p = %v (present %v), want the client's explicit null kept", v, ok)
	}
	if got["top_k"] != float64(20) {
		t.Errorf("top_k = %v, want the default 20", got["top_k"])
	}
	if got["model"] != "m" || got["messages"] == nil {
		t.Errorf("other fields changed: %v", got)
	}
}

// Off unless configured: with no defaults the backend gets the exact bytes.
func TestNoSamplingDefaultsLeavesBodyUntouched(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, "")
	body := `{"model":"m",  "messages":[],"z":1,"a":2}`
	if rec := postJSON(h, "/v1/chat/completions", body); rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if got := b.last(t, "/v1/chat/completions"); !bytes.Equal(got, []byte(body)) {
		t.Fatalf("body changed:\n got %s\nwant %s", got, body)
	}
}

// Defaults are generation settings: a non-generation route is left alone even
// when the stanza has them.
func TestSamplingDefaultsOnlyOnGenerationRoutes(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, "    sampling_defaults: {temperature: 0.6}\n")
	body := `{"model":"m","input":"hello"}`
	if rec := postJSON(h, "/v1/embeddings", body); rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if got := b.last(t, "/v1/embeddings"); !bytes.Equal(got, []byte(body)) {
		t.Fatalf("embeddings body changed: %s", got)
	}
	for _, path := range []string{"/v1/completions", "/completion", "/v1/messages"} {
		if rec := postJSON(h, path, `{"model":"m","prompt":"x"}`); rec.Code != http.StatusOK {
			t.Fatalf("%s status %d", path, rec.Code)
		}
		if got := decodeObj(t, b.last(t, path)); got["temperature"] != 0.6 {
			t.Errorf("%s temperature = %v, want 0.6", path, got["temperature"])
		}
	}
}

// A thinking level's defaults apply when the request asks for that level, on
// top of the stanza's base defaults, and still only where the client was silent.
func TestThinkingLevelSamplingDefaults(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, `    thinking_levels: [low, high]
    sampling_defaults: {temperature: 0.7, top_p: 0.8}
    thinking_sampling_defaults:
      high: {temperature: 1.0, top_p: 0.95}
`)
	cases := []struct {
		body     string
		temp, tp float64
	}{
		{`{"model":"m","messages":[]}`, 0.7, 0.8},
		{`{"model":"m","messages":[],"reasoning_effort":"low"}`, 0.7, 0.8},
		{`{"model":"m","messages":[],"reasoning_effort":"high"}`, 1.0, 0.95},
		{`{"model":"m","messages":[],"reasoning":{"effort":"high"}}`, 1.0, 0.95},
		{`{"model":"m","messages":[],"reasoning_effort":"high","temperature":0.2}`, 0.2, 0.95},
	}
	for _, c := range cases {
		if rec := postJSON(h, "/v1/chat/completions", c.body); rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		got := decodeObj(t, b.last(t, "/v1/chat/completions"))
		if got["temperature"] != c.temp || got["top_p"] != c.tp {
			t.Errorf("%s: temperature=%v top_p=%v, want %v %v", c.body, got["temperature"], got["top_p"], c.temp, c.tp)
		}
	}
}

// A body that is not a JSON object (or not JSON at all) goes through as sent.
// The matcher turns most of these away before the rewrite runs, so this calls
// the rewrite directly with a stanza that has defaults.
func TestSamplingDefaultsSkipNonObjectBodies(t *testing.T) {
	r := spilloverRouter(t, "start_port: 5900\n")
	s := &config.Stanza{ModelID: "m", SamplingDefaults: map[string]float64{"temperature": 0.6}}
	for _, body := range []string{`[1,2]`, `not json`, `  {"model":"m"`, `"str"`} {
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if !r.applySamplingDefaults(httptest.NewRecorder(), req, s) {
			t.Fatalf("%q: rewrite refused", body)
		}
		got, _ := io.ReadAll(req.Body)
		if !bytes.Equal(got, []byte(body)) {
			t.Errorf("body %q changed to %q", body, got)
		}
		if req.ContentLength != int64(len(body)) {
			t.Errorf("%q: Content-Length %d, want %d", body, req.ContentLength, len(body))
		}
	}
	// An empty object gets the fields with no stray comma.
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(` {}`))
	r.applySamplingDefaults(httptest.NewRecorder(), req, s)
	if got, _ := io.ReadAll(req.Body); string(got) != ` {"temperature":0.6}` {
		t.Errorf("empty object became %q", got)
	}
}

func modelsRow(t *testing.T, h http.Handler, id string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/v1/models %d", rec.Code)
	}
	var body struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, row := range body.Data {
		if row["id"] == id {
			return row
		}
	}
	t.Fatalf("no /v1/models row for %s: %s", id, rec.Body.String())
	return nil
}

func TestModelsPublishesDeploymentMetadata(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, `    name: "Example Model"
    hf_repo: owner/example-model
    capabilities: [vision, tools, reasoning]
    context_length: 131072
    max_completion_tokens: 32768
    thinking_levels: [low, medium, high, xhigh]
    sampling_defaults: {temperature: 0.6, top_p: 0.95, top_k: 20}
`)
	row := modelsRow(t, h, "m")
	// The existing fields are unchanged.
	for _, k := range []string{"object", "created", "owned_by", "name", "capabilities", "status", "meta"} {
		if _, ok := row[k]; !ok {
			t.Errorf("existing field %s missing", k)
		}
	}
	if row["context_length"] != float64(131072) || row["max_completion_tokens"] != float64(32768) {
		t.Errorf("limits = %v / %v", row["context_length"], row["max_completion_tokens"])
	}
	tp, _ := row["top_provider"].(map[string]any)
	if tp["context_length"] != float64(131072) || tp["max_completion_tokens"] != float64(32768) {
		t.Errorf("top_provider = %v", row["top_provider"])
	}
	arch, _ := row["architecture"].(map[string]any)
	if fmt.Sprint(arch["input_modalities"]) != "[text image]" || fmt.Sprint(arch["output_modalities"]) != "[text]" {
		t.Errorf("architecture = %v", row["architecture"])
	}
	if fmt.Sprint(row["thinking_levels"]) != "[low medium high xhigh]" {
		t.Errorf("thinking_levels = %v", row["thinking_levels"])
	}
	dp, _ := row["default_parameters"].(map[string]any)
	if dp["temperature"] != 0.6 || dp["top_p"] != 0.95 || dp["top_k"] != float64(20) {
		t.Errorf("default_parameters = %v", row["default_parameters"])
	}
	sp := fmt.Sprint(row["supported_parameters"])
	for _, p := range []string{"temperature", "top_k", "tools", "tool_choice", "reasoning", "max_tokens"} {
		if !strings.Contains(sp, p) {
			t.Errorf("supported_parameters %s lacks %s", sp, p)
		}
	}
	mr, _ := row["meta"].(map[string]any)["modelrouter"].(map[string]any)
	if mr["hf_repo"] != "owner/example-model" || mr["type"] != "model" {
		t.Errorf("meta.modelrouter = %v", mr)
	}
}

// Nothing is guessed: a bare stanza publishes none of the new limits.
func TestModelsOmitsUnknownMetadata(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, "")
	row := modelsRow(t, h, "m")
	for _, k := range []string{"context_length", "max_completion_tokens", "default_parameters", "thinking_levels", "top_provider"} {
		if v, ok := row[k]; ok {
			t.Errorf("%s = %v, want it omitted when unknown", k, v)
		}
	}
}

// supported_parameters in the stanza replaces the derived list.
func TestSupportedParametersOverride(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, "    supported_parameters: [temperature, stop]\n")
	if got := fmt.Sprint(modelsRow(t, h, "m")["supported_parameters"]); got != "[temperature stop]" {
		t.Fatalf("supported_parameters = %s", got)
	}
}

// A model whose command has no --ctx-size (a Strata backend) still publishes
// its context once the backend has reported it, on /v1/models and status.
func TestContextLengthReadFromBackend(t *testing.T) {
	b := newMetaBackend(t, 262144)
	r, h := metaRouter(t, b.URL, "")
	if _, ok := modelsRow(t, h, "m")["context_length"]; ok {
		t.Fatal("context_length published before the backend reported it")
	}
	if _, err := r.Load("m"); err != nil {
		t.Fatalf("load: %v", err)
	}
	waitFor(t, "backend context on /v1/models", func() bool { return modelsRow(t, h, "m")["context_length"] == float64(262144) })
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/_router/status", nil))
	if !strings.Contains(rec.Body.String(), `"context_length":262144`) {
		t.Errorf("/_router/status lacks the backend context: %s", rec.Body.String())
	}
}

// The stanza's own context_length is published as given, and a backend whose
// context the config already states is never asked.
func TestContextLengthFromStanzaSkipsProbe(t *testing.T) {
	b := newMetaBackend(t, 262144)
	r, h := metaRouter(t, b.URL, "    context_length: 65536\n")
	if _, err := r.Load("m"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if got := modelsRow(t, h, "m")["context_length"]; got != float64(65536) {
			t.Fatalf("context_length = %v, want the stanza's 65536", got)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if n := b.propsCalls(); n != 0 {
		t.Fatalf("backend asked for /props %d times, want 0", n)
	}
}

// A backend is asked once per start, however often the catalog is read, and
// loading a model sends it nothing extra.
func TestContextProbeOncePerStart(t *testing.T) {
	b := newMetaBackend(t, 262144)
	r, h := metaRouter(t, b.URL, "")
	if _, err := r.Load("m"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if n := b.propsCalls(); n != 0 {
		t.Fatalf("load sent /props %d times, want 0", n)
	}
	waitFor(t, "backend context on /v1/models", func() bool { return modelsRow(t, h, "m")["context_length"] == float64(262144) })
	for range 5 {
		modelsRow(t, h, "m")
	}
	time.Sleep(100 * time.Millisecond)
	if n := b.propsCalls(); n != 1 {
		t.Fatalf("/props asked %d times, want once per start", n)
	}
}

// A CPU-pinning wrapper's "-c" is not the context size.
func TestCommandContextSkipsTasksetCPUList(t *testing.T) {
	for cmd, want := range map[string]int{
		"taskset -c 14-26,42-54 llama-server --ctx-size 8192 --port 1": 8192,
		"taskset -c 0-3 llama-server -c 4096":                          4096,
		"llama-server -c 32768":                                        32768,
		"taskset -c 0-3 python server.py --engine strata":              0,
	} {
		if got := commandContext(cmd); got != want {
			t.Errorf("%q = %d, want %d", cmd, got, want)
		}
	}
}

// A remote row carries the metadata its peer advertises.
func TestRemoteModelsCarryPeerMetadata(t *testing.T) {
	r := spilloverRouter(t, "start_port: 5900\npeers:\n  - name: alpha\n    kind: router\n    base_url: http://127.0.0.1:9\n")
	r.peers.Set("alpha", &Telemetry{Node: "alpha", Catalog: []string{"far"}, ModelMeta: map[string]*PublishedMeta{
		"far": {ContextLength: 98304, DefaultParameters: map[string]float64{"temperature": 0.6}},
	}})
	h := NewHandler(r, NewLogger(io.Discard, false))
	row := modelsRow(t, h, "far")
	if row["context_length"] != float64(98304) {
		t.Errorf("remote context_length = %v", row["context_length"])
	}
	if dp, _ := row["default_parameters"].(map[string]any); dp["temperature"] != 0.6 {
		t.Errorf("remote default_parameters = %v", row["default_parameters"])
	}
	// And this node advertises its own stanzas' metadata to peers.
	r2 := spilloverRouter(t, "start_port: 5900\nstanzas:\n  - model_id: near\n    command: \"x --port {port}\"\n    vram_mb: 0\n    context_length: 4096\n")
	if m := r2.TelemetrySnapshot().ModelMeta["near"]; m == nil || m.ContextLength != 4096 {
		t.Errorf("telemetry model_meta = %+v", r2.TelemetrySnapshot().ModelMeta)
	}
}
