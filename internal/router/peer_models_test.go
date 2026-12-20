package router

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeCatalog is an OpenAI-compatible upstream whose /models list can change
// and fail on demand. It records the Authorization of each list call.
type fakeCatalog struct {
	*httptest.Server
	body  atomic.Value // string
	fail  atomic.Bool
	calls atomic.Int32
	auth  atomic.Value // string
}

func newFakeCatalog(t *testing.T, body string) *fakeCatalog {
	t.Helper()
	f := &fakeCatalog{}
	f.body.Store(body)
	f.auth.Store("")
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/models") {
			f.calls.Add(1)
			f.auth.Store(req.Header.Get("Authorization"))
			if f.fail.Load() {
				http.Error(w, "down", http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, f.body.Load().(string))
			return
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(f.Close)
	return f
}

const catalogBody = `{"data":[
 {"id":"vendor/alpha-large","context_length":200000,"top_provider":{"context_length":200000,"max_completion_tokens":64000}},
 {"id":"vendor/alpha-small","context_length":32768},
 {"id":"vendor/alpha-preview"},
 {"id":"other/beta"}
]}`

func discoverRouter(t *testing.T, url, extra string) *Router {
	t.Helper()
	return spilloverRouter(t, "start_port: 5900\ndiscovery: {enabled: false}\npeers:\n  - name: hosted\n    kind: openai\n    base_url: "+url+
		"\n    discover_models: true\n"+extra)
}

func modelIDs(r *Router) []string {
	var out []string
	for _, m := range r.AllModelStatuses() {
		out = append(out, m.ID)
	}
	return out
}

// Only ids matching include and not exclude are added, merged with the
// static list, and they route.
func TestPeerModelDiscoveryFilters(t *testing.T) {
	f := newFakeCatalog(t, catalogBody)
	r := discoverRouter(t, f.URL, "    models: [static-one]\n    include: [\"vendor/alpha-*\"]\n    exclude: [\"*-preview\"]\n")
	r.discoverPeerModelsOnce()
	got := fmt.Sprint(modelIDs(r))
	for _, want := range []string{"static-one", "vendor/alpha-large", "vendor/alpha-small"} {
		if !strings.Contains(got, want) {
			t.Errorf("catalog %s lacks %s", got, want)
		}
	}
	for _, gone := range []string{"vendor/alpha-preview", "other/beta"} {
		if strings.Contains(got, gone) {
			t.Errorf("catalog %s has filtered %s", got, gone)
		}
	}
	if rec := chat(r, "vendor/alpha-large"); rec.Code != http.StatusOK {
		t.Fatalf("discovered model does not route: %d %s", rec.Code, rec.Body.String())
	}
}

// A failed fetch keeps the last good list; the next good fetch replaces it.
func TestPeerModelDiscoveryKeepsLastGood(t *testing.T) {
	f := newFakeCatalog(t, catalogBody)
	r := discoverRouter(t, f.URL, "    include: [\"*\"]\n")
	r.discoverPeerModelsOnce()
	f.fail.Store(true)
	r.discoverPeerModelsOnce()
	if !strings.Contains(fmt.Sprint(modelIDs(r)), "other/beta") {
		t.Fatalf("a failed fetch dropped the list: %v", modelIDs(r))
	}
	f.fail.Store(false)
	f.body.Store(`{"data":[{"id":"new/gamma"}]}`)
	r.discoverPeerModelsOnce()
	got := fmt.Sprint(modelIDs(r))
	if !strings.Contains(got, "new/gamma") || strings.Contains(got, "other/beta") {
		t.Fatalf("list not replaced: %s", got)
	}
}

// The fetch failure is logged once per change of state, not every round.
func TestPeerModelDiscoveryLogsOncePerState(t *testing.T) {
	f := newFakeCatalog(t, catalogBody)
	r := discoverRouter(t, f.URL, "    include: [\"*\"]\n")
	f.fail.Store(true)
	for range 3 {
		r.discoverPeerModelsOnce()
	}
	logs := strings.Join(r.logger.RecentMesh(0), "\n")
	if n := strings.Count(logs, "model list from hosted failed"); n != 1 {
		t.Fatalf("failure logged %d times, want once:\n%s", n, logs)
	}
	f.fail.Store(false)
	r.discoverPeerModelsOnce()
	r.discoverPeerModelsOnce()
	logs = strings.Join(r.logger.RecentMesh(0), "\n")
	if n := strings.Count(logs, "model list from hosted: "); n != 1 {
		t.Fatalf("recovery logged %d times, want once:\n%s", n, logs)
	}
}

// The list call sends the peer's own key (api_key_env) and nothing else.
func TestPeerModelDiscoverySendsPeerKey(t *testing.T) {
	t.Setenv("MR_TEST_HOSTED_KEY", "fictional-hosted-key")
	f := newFakeCatalog(t, catalogBody)
	r := discoverRouter(t, f.URL, "    include: [\"*\"]\n    api_key_env: MR_TEST_HOSTED_KEY\n")
	r.discoverPeerModelsOnce()
	if a := f.auth.Load().(string); a != "Bearer fictional-hosted-key" {
		t.Fatalf("list Authorization = %q", redactForTest(a))
	}
}

// Context and output limits the upstream reports show on /v1/models.
func TestPeerModelDiscoveryPublishesLimits(t *testing.T) {
	f := newFakeCatalog(t, catalogBody)
	r := discoverRouter(t, f.URL, "    include: [\"vendor/*\"]\n")
	r.discoverPeerModelsOnce()
	h := NewHandler(r, NewLogger(io.Discard, false))
	row := modelsRow(t, h, "vendor/alpha-large")
	if row["context_length"] != float64(200000) || row["max_completion_tokens"] != float64(64000) {
		t.Fatalf("limits = %v / %v", row["context_length"], row["max_completion_tokens"])
	}
	if _, ok := modelsRow(t, h, "vendor/alpha-preview")["context_length"]; ok {
		t.Error("context published for a model that reports none")
	}
}

// The list URL keeps a path in base_url: .../api/v1 lists .../api/v1/models.
func TestPeerModelsURL(t *testing.T) {
	for base, want := range map[string]string{
		"https://example.test/api/v1": "https://example.test/api/v1/models",
		"https://example.test/v1":     "https://example.test/v1/models",
		"http://127.0.0.1:8080":       "http://127.0.0.1:8080/v1/models",
	} {
		if got := peerModelsURL(base); got != want {
			t.Errorf("%s -> %s, want %s", base, got, want)
		}
	}
}

// The refresh is hourly by default and only for discover_models peers.
func TestPeerModelDiscoverySchedule(t *testing.T) {
	f := newFakeCatalog(t, catalogBody)
	r := spilloverRouter(t, "start_port: 5900\ndiscovery: {enabled: false}\npeers:\n  - name: plain\n    kind: openai\n    base_url: "+f.URL+"\n    models: [x]\n")
	r.discoverPeerModelsOnce()
	if f.calls.Load() != 0 {
		t.Fatalf("a peer without discover_models was listed %d times", f.calls.Load())
	}
	if peerDiscoverEvery(r.cfg()) != time.Hour {
		t.Fatalf("default interval %v, want 1h", peerDiscoverEvery(r.cfg()))
	}
}
