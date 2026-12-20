package router

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// headerRecorder is a fake upstream that records the credential headers of
// every request it gets, by path.
type headerRecorder struct {
	*httptest.Server
	mu   sync.Mutex
	seen map[string][]http.Header
}

func newHeaderRecorder(t *testing.T) *headerRecorder {
	t.Helper()
	h := &headerRecorder{seen: map[string][]http.Header{}}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		h.mu.Lock()
		h.seen[req.URL.Path] = append(h.seen[req.URL.Path], req.Header.Clone())
		h.mu.Unlock()
		switch req.URL.Path {
		case "/health":
		case "/_router/telemetry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"node":"far","catalog":["far-model"],"timestamp":1}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *headerRecorder) last(t *testing.T, path string) http.Header {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	got := h.seen[path]
	if len(got) == 0 {
		t.Fatalf("upstream saw no request on %s (saw %v)", path, h.paths())
	}
	return got[len(got)-1]
}

func (h *headerRecorder) paths() []string {
	var out []string
	for p := range h.seen {
		out = append(out, p)
	}
	return out
}

const clientKey = "fictional-client-key-243"

func sendWithClientKey(h http.Handler, model, how string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"`+model+`","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	switch how {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+clientKey)
	case "x-api-key":
		req.Header.Set("X-Api-Key", clientKey)
	case "basic":
		req.SetBasicAuth("user", clientKey)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func peerRouter(t *testing.T, kind, url, extra string) http.Handler {
	t.Helper()
	r := spilloverRouter(t, "start_port: 5900\ndiscovery: {enabled: false}\npeers:\n  - name: far\n    kind: "+kind+
		"\n    base_url: "+url+"\n    models: [far-model]\n"+extra)
	if kind == "router" {
		r.peers.Set("far", &Telemetry{Node: "far", Catalog: []string{"far-model"}})
	}
	return NewHandler(r, NewLogger(io.Discard, false))
}

// No client credential, in any of the three forms the router accepts, reaches
// a peer of either kind.
func TestClientKeyNeverReachesAPeer(t *testing.T) {
	for _, kind := range []string{"openai", "router"} {
		for _, how := range []string{"bearer", "x-api-key", "basic"} {
			up := newHeaderRecorder(t)
			h := peerRouter(t, kind, up.URL, "")
			if rec := sendWithClientKey(h, "far-model", how); rec.Code != http.StatusOK {
				t.Fatalf("%s/%s: status %d %s", kind, how, rec.Code, rec.Body.String())
			}
			got := up.last(t, "/v1/chat/completions")
			for _, name := range []string{"Authorization", "X-Api-Key"} {
				if v := got.Get(name); v != "" {
					t.Errorf("%s peer, client %s: %s reached the peer", kind, how, name)
				}
			}
		}
	}
}

// A peer with api_key_env gets that key as a Bearer token, never the client's.
func TestPeerGetsItsOwnKey(t *testing.T) {
	t.Setenv("MR_TEST_FAR_KEY", "fictional-peer-key-243")
	for _, kind := range []string{"openai", "router"} {
		up := newHeaderRecorder(t)
		h := peerRouter(t, kind, up.URL, "    api_key_env: MR_TEST_FAR_KEY\n")
		if rec := sendWithClientKey(h, "far-model", "bearer"); rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d", kind, rec.Code)
		}
		got := up.last(t, "/v1/chat/completions")
		if a := got.Get("Authorization"); a != "Bearer fictional-peer-key-243" {
			t.Errorf("%s peer: Authorization = %q, want the peer's own key", kind, redactForTest(a))
		}
		if got.Get("X-Api-Key") != "" {
			t.Errorf("%s peer: X-Api-Key reached the peer", kind)
		}
		if kind == "router" {
			if a := up.last(t, "/_router/load").Get("Authorization"); a != "Bearer fictional-peer-key-243" {
				t.Errorf("router peer load: Authorization = %q, want the peer's key", redactForTest(a))
			}
		}
	}
}

// Router-to-router traffic with no key configured sends no Authorization.
func TestPeerWithoutKeyGetsNoAuthorization(t *testing.T) {
	up := newHeaderRecorder(t)
	h := peerRouter(t, "router", up.URL, "")
	if rec := sendWithClientKey(h, "far-model", ""); rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	for _, p := range []string{"/_router/load", "/v1/chat/completions"} {
		if a := up.last(t, p).Get("Authorization"); a != "" {
			t.Errorf("%s: Authorization %q sent with no key configured", p, redactForTest(a))
		}
	}
}

// The telemetry poll sends the peer's key, so a router peer that requires
// API keys can be synced.
func TestTelemetrySyncSendsPeerKey(t *testing.T) {
	t.Setenv("MR_TEST_FAR_KEY", "fictional-peer-key-243")
	up := newHeaderRecorder(t)
	r := spilloverRouter(t, "start_port: 5900\ndiscovery: {enabled: false}\npeers:\n  - name: far\n    kind: router\n    base_url: "+
		up.URL+"\n    api_key_env: MR_TEST_FAR_KEY\n")
	s := NewPeerSyncer(r.PeerList, r.peers, time.Hour, NewLogger(io.Discard, false))
	s.syncOnce()
	if a := up.last(t, "/_router/telemetry").Get("Authorization"); a != "Bearer fictional-peer-key-243" {
		t.Fatalf("telemetry Authorization = %q", redactForTest(a))
	}
}

// Our own backends still get the client's header: a llama-server started with
// --api-key needs it, and it never leaves this host.
func TestLocalBackendStillGetsClientKey(t *testing.T) {
	up := newHeaderRecorder(t)
	_, h := metaRouter(t, up.URL, "")
	if rec := sendWithClientKey(h, "m", "bearer"); rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if a := up.last(t, "/v1/chat/completions").Get("Authorization"); a != "Bearer "+clientKey {
		t.Fatalf("local backend Authorization = %q, want the client's", redactForTest(a))
	}
}

// The peer's key never shows in status, telemetry or the model list.
func TestPeerKeyNotPublished(t *testing.T) {
	t.Setenv("MR_TEST_FAR_KEY", "fictional-peer-key-243")
	up := newHeaderRecorder(t)
	h := peerRouter(t, "openai", up.URL, "    api_key_env: MR_TEST_FAR_KEY\n")
	for _, p := range []string{"/_router/status", "/_router/telemetry", "/v1/models"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if strings.Contains(rec.Body.String(), "fictional-peer-key-243") {
			t.Errorf("%s publishes the peer key", p)
		}
	}
}

func redactForTest(v string) string {
	if v == "" {
		return ""
	}
	if strings.Contains(v, clientKey) {
		return "<the client's key>"
	}
	return "<other value>"
}
