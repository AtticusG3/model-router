package router

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func pauseCall(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", path, nil))
	return rec
}

func chatTo(h http.Handler, model string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/v1/chat/completions",
		bytes.NewBufferString(`{"model":"`+model+`","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// A paused model refuses new local requests with 503 and Retry-After, and
// serves again once resumed.
func TestPauseModelRefusesThenResumes(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, "")
	if rec := pauseCall(h, "/_router/pause/m"); rec.Code != http.StatusOK {
		t.Fatalf("pause: %d %s", rec.Code, rec.Body.String())
	}
	rec := chatTo(h, "m")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("paused: status %d Retry-After %q, want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), "paused") {
		t.Errorf("body %q does not say paused", rec.Body.String())
	}
	if rec := pauseCall(h, "/_router/resume/m"); rec.Code != http.StatusOK {
		t.Fatalf("resume: %d", rec.Code)
	}
	if rec := chatTo(h, "m"); rec.Code != http.StatusOK {
		t.Fatalf("resumed: status %d %s", rec.Code, rec.Body.String())
	}
}

// A whole-node pause covers every model; resuming one model does not lift it.
func TestPauseNode(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, "")
	pauseCall(h, "/_router/pause")
	if rec := chatTo(h, "m"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("node paused: status %d", rec.Code)
	}
	pauseCall(h, "/_router/resume/m")
	if rec := chatTo(h, "m"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("model resume lifted a node pause: status %d", rec.Code)
	}
	pauseCall(h, "/_router/resume")
	if rec := chatTo(h, "m"); rec.Code != http.StatusOK {
		t.Fatalf("node resumed: status %d", rec.Code)
	}
}

// A paused model's request goes to a peer that has it, rather than a 503.
func TestPausedModelSpillsToPeer(t *testing.T) {
	far := newWalkPeer(t, http.StatusOK, "")
	r := spilloverRouter(t, `
start_port: 5900
discovery: {enabled: false}
stanzas:
  - model_id: shared-model
    command: "x --port {port}"
    vram_mb: 0
peers:
  - name: alpha
    kind: router
    base_url: http://127.0.0.1:9
    models: [shared-model]
`)
	r.cfg().Peer("alpha").BaseURL = far.srv.URL
	r.peers.Set("alpha", &Telemetry{Node: "alpha"})
	h := NewHandler(r, NewLogger(io.Discard, false))
	pauseCall(h, "/_router/pause/shared-model")
	if rec := chatTo(h, "shared-model"); rec.Code != http.StatusOK || far.chats.Load() != 1 {
		t.Fatalf("status %d, peer chats %d: want the peer to serve it", rec.Code, far.chats.Load())
	}
}

// A peer asking this node to load a paused model is refused, so the mesh
// does not route around the pause through /_router/load.
func TestPausedModelRefusesPeerLoad(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, "")
	pauseCall(h, "/_router/pause/m")
	req := httptest.NewRequest("POST", "/_router/load", strings.NewReader(`{"model_id":"m"}`))
	req.Header.Set("X-Model-Router-Peer", "other")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("peer load of paused model: %d, want 503 with Retry-After", rec.Code)
	}
}

// Telemetry tells peers what is paused, and a peer leaves a paused model out
// of its walk.
func TestPauseInTelemetryAndPeerSkipsIt(t *testing.T) {
	b := newMetaBackend(t, 0)
	r, h := metaRouter(t, b.URL, "")
	pauseCall(h, "/_router/pause/m")
	if got := r.TelemetrySnapshot().Paused; len(got) != 1 || got[0] != "m" {
		t.Fatalf("telemetry paused = %v", got)
	}
	pauseCall(h, "/_router/pause")
	if !r.TelemetrySnapshot().NodePaused {
		t.Fatal("telemetry node_paused not set")
	}

	far := newWalkPeer(t, http.StatusOK, "")
	o := walkRouter(t, "", far)
	o.peers.Set("alpha", &Telemetry{Node: "alpha", Paused: []string{"shared-model"}})
	if ranked, _ := o.rankPeers("shared-model", false); len(ranked) != 0 {
		t.Errorf("paused model ranked: %v", ranked)
	}
	o.peers.Set("alpha", &Telemetry{Node: "alpha", NodePaused: true})
	if ranked, _ := o.rankPeers("shared-model", false); len(ranked) != 0 {
		t.Errorf("paused node ranked: %v", ranked)
	}
}

// Pause state survives a restart through the state file.
func TestPauseStatePersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pause.json")
	b := newMetaBackend(t, 0)
	_, h1 := metaRouterWith(t, b.URL, "pause_state_file: "+path+"\n", "")
	pauseCall(h1, "/_router/pause/m")
	pauseCall(h1, "/_router/pause")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("state file not written: %v", err)
	}
	r2, h2 := metaRouterWith(t, b.URL, "pause_state_file: "+path+"\n", "")
	st := r2.PauseState()
	if !st.Node || len(st.Models) != 1 || st.Models[0] != "m" {
		t.Fatalf("restored %+v, want node and m paused", st)
	}
	if rec := chatTo(h2, "m"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("restarted router served a paused model: %d", rec.Code)
	}
	pauseCall(h2, "/_router/resume")
	pauseCall(h2, "/_router/resume/m")
	var saved PauseState
	raw, _ := os.ReadFile(path)
	if err := json.Unmarshal(raw, &saved); err != nil || saved.Node || len(saved.Models) != 0 {
		t.Fatalf("after resume the file says %s (%v)", raw, err)
	}
}

// Requests already running finish; ?unload=true unloads once they end.
func TestPauseLetsInFlightFinishAndUnloadOptIn(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/health" {
			return
		}
		select {
		case <-release:
		case <-req.Context().Done():
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	// Free the held request before Close, even when an assertion fails
	// first, so a failing run reports instead of hanging.
	defer b.Close()
	defer free()
	r, h := metaRouter(t, b.URL, "")
	done := make(chan int, 1)
	go func() { done <- chatTo(h, "m").Code }()
	waitFor(t, "request in flight", func() bool { return r.inFlight("m") == 1 })
	if rec := pauseCall(h, "/_router/pause/m?unload=true"); rec.Code != http.StatusOK {
		t.Fatalf("pause: %d", rec.Code)
	}
	time.Sleep(50 * time.Millisecond)
	if st := r.modelState("m"); st != StateRunning {
		t.Fatalf("model state %v while a request runs, want running", st)
	}
	free()
	if code := <-done; code != http.StatusOK {
		t.Fatalf("in-flight request: %d, want it to finish", code)
	}
	waitFor(t, "unload after drain", func() bool { return r.modelState("m") != StateRunning })

	// Without unload the model stays loaded.
	b2 := newMetaBackend(t, 0)
	r2, h2 := metaRouter(t, b2.URL, "")
	if _, err := r2.Load("m"); err != nil {
		t.Fatal(err)
	}
	pauseCall(h2, "/_router/pause/m")
	time.Sleep(100 * time.Millisecond)
	if st := r2.modelState("m"); st != StateRunning {
		t.Fatalf("plain pause unloaded the model: %v", st)
	}
}

// Unknown models and wrong methods are refused.
func TestPauseValidation(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, "")
	if rec := pauseCall(h, "/_router/pause/nope"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown model: %d, want 404", rec.Code)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/_router/pause", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET pause: %d, want 405", rec.Code)
	}
}

// Status and metrics report the pause.
func TestPauseReported(t *testing.T) {
	b := newMetaBackend(t, 0)
	_, h := metaRouter(t, b.URL, "")
	pauseCall(h, "/_router/pause/m")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/_router/status", nil))
	if !strings.Contains(rec.Body.String(), `"paused":{"node":false,"models":["m"]}`) {
		t.Errorf("status lacks the pause: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(rec.Body.String(), `model_router_paused{node="test",model="m"} 1`) {
		t.Errorf("metrics lack the pause")
	}
}

// The dashboard has the node toggle and per-model pause buttons, and keeps
// pause state on the server only.
func TestEmbeddedUIPauseControls(t *testing.T) {
	for _, want := range []string{
		`id="node-pause"`, "/_router/'+(on?'pause':'resume')", `data-act="pause"`, `data-act="resume"`,
		"status.paused", ".state.paused",
	} {
		if !strings.Contains(webUIHTML, want) {
			t.Errorf("embedded UI missing %q", want)
		}
	}
}

// The pause controls render and post correctly under the real UI script.
func TestEmbeddedUIPauseBehaviour(t *testing.T) {
	runUIScript(t, "pause_ui_test.js")
}
