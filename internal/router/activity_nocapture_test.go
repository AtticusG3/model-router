package router

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"model-router/internal/config"
)

// noCapRouter is router-a with digger pointed at a fake peer and extra
// activity config; it returns the headers the peer saw on its last call.
func noCapRouter(t *testing.T, activity string) (*Router, http.Handler, func() http.Header) {
	t.Helper()
	var mu sync.Mutex
	var seen http.Header
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/_router/load" {
			return
		}
		mu.Lock()
		seen = req.Header.Clone()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"secret answer"}}],"usage":{"prompt_tokens":4,"completion_tokens":7},"timings":{"prompt_ms":20,"predicted_ms":70}}`))
	}))
	t.Cleanup(peer.Close)
	raw, err := os.ReadFile("../../test/router-a.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(append(raw, []byte("\nactivity:\n"+activity)...))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Peer("digger").BaseURL = peer.URL
	r := New(cfg, NewLogger(io.Discard, false), "router-a")
	return r, NewHandler(r, NewLogger(io.Discard, false)), func() http.Header {
		mu.Lock()
		defer mu.Unlock()
		return seen
	}
}

func sendChat(h http.Handler, hdr map[string]string, remote string) {
	req := httptest.NewRequest("POST", "/v1/chat/completions",
		bytes.NewBufferString(`{"model":"digger/remote-model","messages":[{"role":"user","content":"my secret prompt"}]}`))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if remote != "" {
		req.RemoteAddr = remote
	}
	h.ServeHTTP(httptest.NewRecorder(), req)
}

// A request with a no-capture key keeps its timing and tokens but no body;
// another key is captured as usual.
func TestNoCaptureByKey(t *testing.T) {
	t.Setenv("MR_TEST_NOCAP_KEY", "fictional-quiet-key")
	r, h, _ := noCapRouter(t, "  no_capture:\n    key_envs: [MR_TEST_NOCAP_KEY]\n")
	sendChat(h, map[string]string{"Authorization": "Bearer fictional-quiet-key"}, "")
	sendChat(h, map[string]string{"Authorization": "Bearer fictional-other-key"}, "")
	rows := r.activity.List()
	if len(rows) != 2 {
		t.Fatalf("rows = %d", len(rows))
	}
	quiet, loud := rows[1], rows[0]
	if !quiet.NoCapture || quiet.HasCapture || quiet.Tokens.CompletionTokens != 7 {
		t.Fatalf("no-capture row = %+v, want tokens kept and no capture", quiet)
	}
	if _, ok := r.activity.Capture(quiet.ID); ok {
		t.Fatal("capture stored for a no-capture key")
	}
	if loud.NoCapture || !loud.HasCapture {
		t.Fatalf("other key row = %+v, want captured", loud)
	}
}

// A source address on the list is not captured, and the prompt preview of a
// running row is never filled.
func TestNoCaptureBySource(t *testing.T) {
	r, h, _ := noCapRouter(t, "  no_capture:\n    sources: [10.99.7.0/24]\n")
	sendChat(h, nil, "10.99.7.2:5000")
	sendChat(h, nil, "10.99.8.2:5000")
	rows := r.activity.List()
	if !rows[1].NoCapture || rows[1].HasCapture || rows[0].NoCapture || !rows[0].HasCapture {
		t.Fatalf("rows = %+v", rows)
	}
}

// A no-capture request spilled to a peer carries the no-capture mark; a
// captured one does not, and a client cannot set the mark itself.
func TestNoCaptureMarkGoesToPeer(t *testing.T) {
	t.Setenv("MR_TEST_NOCAP_KEY", "fictional-quiet-key")
	_, h, seen := noCapRouter(t, "  no_capture:\n    key_envs: [MR_TEST_NOCAP_KEY]\n")
	sendChat(h, map[string]string{"Authorization": "Bearer fictional-quiet-key"}, "")
	if seen().Get(noCaptureHeader) != "1" {
		t.Fatalf("peer headers %v lack the no-capture mark", seen())
	}
	sendChat(h, map[string]string{noCaptureHeader: "1"}, "")
	if v := seen().Get(noCaptureHeader); v != "" {
		t.Fatalf("client-set mark forwarded as %q", v)
	}
}

// A peer's no-capture mark is believed only on a peer-proxied request.
func TestNoCaptureMarkTrustedFromPeersOnly(t *testing.T) {
	r, _, _ := noCapRouter(t, "  no_capture: {}\n")
	client := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	client.Header.Set(noCaptureHeader, "1")
	if r.noCapture(client) {
		t.Fatal("a client turned capture off for itself; only peers may")
	}
	fromPeer := client.Clone(client.Context())
	fromPeer.Header.Set("X-Model-Router-Peer", "digger")
	if !r.noCapture(fromPeer) {
		t.Fatal("peer's no-capture mark ignored")
	}
	listed, _, _ := noCapRouter(t, "  no_capture:\n    peers: [bravo]\n")
	pr := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	pr.Header.Set("X-Model-Router-Peer", "bravo")
	if !listed.noCapture(pr) {
		t.Fatal("listed peer captured")
	}
}

// A no-capture row is never written to the store with a body.
func TestNoCaptureNotStored(t *testing.T) {
	t.Setenv("MR_TEST_NOCAP_KEY", "fictional-quiet-key")
	dir := t.TempDir()
	r, h, _ := noCapRouter(t, "  store: {path: "+dir+"/a.jsonl}\n  no_capture:\n    key_envs: [MR_TEST_NOCAP_KEY]\n")
	sendChat(h, map[string]string{"Authorization": "Bearer fictional-quiet-key"}, "")
	r.activity.store.close()
	b, err := os.ReadFile(dir + "/a.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"my secret prompt", "secret answer", "fictional-quiet-key"} {
		if strings.Contains(string(b), s) {
			t.Fatalf("store holds %q: %s", s, b)
		}
	}
	if !strings.Contains(string(b), `"no_capture":true`) {
		t.Fatalf("store row lacks the no_capture flag: %s", b)
	}
}

// A local backend never sees the no-capture mark, even one a client sent.
func TestNoCaptureMarkNotSentToLocalBackend(t *testing.T) {
	up := newHeaderRecorder(t)
	_, h := metaRouter(t, up.URL, "")
	req := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewBufferString(`{"model":"m","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(noCaptureHeader, "1")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if v := up.last(t, "/v1/chat/completions").Get(noCaptureHeader); v != "" {
		t.Fatalf("local backend got the mark %q", v)
	}
}
