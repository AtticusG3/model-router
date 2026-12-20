package router

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"model-router/internal/config"
)

// cmdLog records the command line of every spawn.
type cmdLog struct {
	mu   sync.Mutex
	cmds []string
}

func (l *cmdLog) spawn(cmd string, _ []string) (Proc, error) {
	l.mu.Lock()
	l.cmds = append(l.cmds, cmd)
	l.mu.Unlock()
	return newFakeProc(), nil
}

func (l *cmdLog) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.cmds) == 0 {
		return ""
	}
	return l.cmds[len(l.cmds)-1]
}

// variantModel is a 30000 MB model on GPU 1 (32768 MB) with two smaller
// variants: 18000 MB at 64k and 12000 MB at 32k.
func variantModel(extra string) string {
	return `  - model_id: m
    command: "fake -m q8.gguf --ctx-size 131072 --port {port}"
    vram_mb: 30000
    device: "1"
    idle_ttl_seconds: 300
    health_check: /
    spin_up_seconds: 5
    port: PORT
    variants:
      - {name: q4-64k, command: "fake -m q4.gguf --ctx-size 65536 --port {port}", vram_mb: 18000}
      - {name: q4-32k, command: "fake -m q4.gguf --ctx-size 32768 --port {port}", vram_mb: 12000}
` + extra
}

func variantRouter(t *testing.T, others string) (*Router, *cmdLog) {
	t.Helper()
	r, _ := placementRouter(t, others+variantModel(""))
	log := &cmdLog{}
	r.spawn = log.spawn
	r.cfg().AdmitTimeoutSeconds = 1
	return r, log
}

// With a busy model holding the card, the largest variant that fits is
// served and the busy model is left alone.
func TestVariantServedWhenBusyModelHoldsTheCard(t *testing.T) {
	r, log := variantRouter(t, stanzaYAML("busy", 16000, "1"))
	mustLoad(t, r, "busy")
	r.holdOccupancy("busy")
	defer r.releaseOccupancy(Target{Local: "busy"})

	mustLoad(t, r, "m")
	if !strings.Contains(log.last(), "q4.gguf --ctx-size 32768") {
		t.Fatalf("spawned %q, want the 32k variant (16768 MB free)", log.last())
	}
	if r.managed["busy"] == nil {
		t.Fatal("the busy model was evicted")
	}
	if v := r.runningVariant("m"); v != "q4-32k" {
		t.Fatalf("running variant = %q, want q4-32k", v)
	}
}

// A variant that fits without evicting beats evicting an idle model.
func TestVariantBeatsEvictingIdle(t *testing.T) {
	r, log := variantRouter(t, stanzaYAML("idle", 14000, "1"))
	mustLoad(t, r, "idle")
	mustLoad(t, r, "m")
	if !strings.Contains(log.last(), "--ctx-size 65536") {
		t.Fatalf("spawned %q, want the 64k variant (18768 MB free)", log.last())
	}
	if r.managed["idle"] == nil {
		t.Fatal("an idle model was evicted although a variant fitted")
	}
}

// Stale models are still evicted first, so the full model runs.
func TestStaleEvictedBeforeVariant(t *testing.T) {
	r, log := variantRouter(t, stanzaYAML("stale", 14000, "1"))
	r.cfg().Stanza("stale").IdleTTLSeconds = 1
	mustLoad(t, r, "stale")
	r.managed["stale"].setLastUsed(time.Now().Add(-time.Minute))
	mustLoad(t, r, "m")
	if !strings.Contains(log.last(), "q8.gguf --ctx-size 131072") {
		t.Fatalf("spawned %q, want the full model after evicting the stale one", log.last())
	}
	if r.runningVariant("m") != "" {
		t.Fatalf("variant %q running, want the full model", r.runningVariant("m"))
	}
}

// With room for the full model, it is used.
func TestFullModelWhenItFits(t *testing.T) {
	r, log := variantRouter(t, "")
	mustLoad(t, r, "m")
	if !strings.Contains(log.last(), "q8.gguf") || r.runningVariant("m") != "" {
		t.Fatalf("spawned %q (variant %q), want the full model", log.last(), r.runningVariant("m"))
	}
}

// When neither the model nor any variant fits without touching a busy
// model, the request waits and then fails as before; the busy model stays.
func TestNoVariantFitsWaitsAsBefore(t *testing.T) {
	r, _ := variantRouter(t, stanzaYAML("busy", 30000, "1"))
	mustLoad(t, r, "busy")
	r.holdOccupancy("busy")
	defer r.releaseOccupancy(Target{Local: "busy"})
	if _, err := r.load(t.Context(), "m", true, true); err == nil {
		t.Fatal("load succeeded with no room for any variant")
	}
	if r.managed["busy"] == nil {
		t.Fatal("busy model evicted")
	}
}

// No swap-up: a running variant stays when room frees; once it is unloaded
// the next load takes the full model.
func TestNoSwapUpUntilIdleOut(t *testing.T) {
	r, log := variantRouter(t, stanzaYAML("busy", 16000, "1"))
	mustLoad(t, r, "busy")
	r.holdOccupancy("busy")
	mustLoad(t, r, "m")
	r.releaseOccupancy(Target{Local: "busy"})
	if err := r.Unload("busy"); err != nil {
		t.Fatal(err)
	}
	mustLoad(t, r, "m")
	if r.runningVariant("m") != "q4-32k" {
		t.Fatalf("variant %q after room freed, want q4-32k kept", r.runningVariant("m"))
	}
	if err := r.Unload("m"); err != nil {
		t.Fatal(err)
	}
	mustLoad(t, r, "m")
	if !strings.Contains(log.last(), "q8.gguf") || r.runningVariant("m") != "" {
		t.Fatalf("after unload spawned %q, want the full model", log.last())
	}
}

// /v1/models and status report the running variant's context and name.
func TestVariantContextAndStatus(t *testing.T) {
	r, _ := variantRouter(t, stanzaYAML("busy", 16000, "1"))
	h := NewHandler(r, NewLogger(io.Discard, false))
	if got := modelsRow(t, h, "m")["context_length"]; got != float64(131072) {
		t.Fatalf("stopped context = %v, want the full model's 131072", got)
	}
	mustLoad(t, r, "busy")
	r.holdOccupancy("busy")
	defer r.releaseOccupancy(Target{Local: "busy"})
	mustLoad(t, r, "m")
	if got := modelsRow(t, h, "m")["context_length"]; got != float64(32768) {
		t.Fatalf("running variant context = %v, want 32768", got)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/_router/status", nil))
	if !strings.Contains(rec.Body.String(), `"variant":"q4-32k"`) {
		t.Errorf("status lacks the variant: %s", rec.Body.String())
	}
	var vram int64
	for _, ms := range r.AllModelStatuses() {
		if ms.ID == "m" {
			vram = ms.VramMB
		}
	}
	if vram != 12000 {
		t.Errorf("status vram_mb = %d, want the variant's 12000", vram)
	}
}

// A config reload that leaves the stanza as it is keeps the running variant.
func TestReloadKeepsRunningVariant(t *testing.T) {
	r, log := variantRouter(t, stanzaYAML("busy", 16000, "1"))
	mustLoad(t, r, "busy")
	r.holdOccupancy("busy")
	defer r.releaseOccupancy(Target{Local: "busy"})
	mustLoad(t, r, "m")
	spawns := len(log.cmds)
	next, err := config.Parse([]byte(strings.ReplaceAll("start_port: 5900\nstanzas:\n"+stanzaYAML("busy", 16000, "1")+variantModel(""),
		"PORT", fmt.Sprint(r.cfg().Stanza("m").Port))))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Apply(next); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(log.cmds) != spawns || r.runningVariant("m") != "q4-32k" {
		t.Fatalf("reload restarted the variant (spawns %d -> %d, variant %q)", spawns, len(log.cmds), r.runningVariant("m"))
	}
}

// localCanServe counts a variant that fits, so a request is not spilled to a
// peer when a variant can run here.
func TestLocalCanServeCountsVariants(t *testing.T) {
	r, _ := variantRouter(t, stanzaYAML("busy", 16000, "1"))
	mustLoad(t, r, "busy")
	r.holdOccupancy("busy")
	defer r.releaseOccupancy(Target{Local: "busy"})
	if !r.localCanServe(r.cfg().Stanza("m")) {
		t.Fatal("localCanServe false although a variant fits")
	}
}

// A model already starting or running keeps its launch even when the full
// model would now fit (a concurrent load must not retarget it).
func TestChooseLaunchKeepsRunningLaunch(t *testing.T) {
	r, _ := variantRouter(t, stanzaYAML("busy", 16000, "1"))
	mustLoad(t, r, "busy")
	r.holdOccupancy("busy")
	mustLoad(t, r, "m")
	r.releaseOccupancy(Target{Local: "busy"})
	if err := r.Unload("busy"); err != nil {
		t.Fatal(err)
	}
	s := r.cfg().Stanza("m")
	r.mu.Lock()
	m := r.managed["m"]
	r.mu.Unlock()
	if got := r.chooseLaunch("m", s, m, true); got.VariantName != "q4-32k" {
		t.Fatalf("chooseLaunch on a running variant = %q, want q4-32k kept", got.VariantName)
	}
}

// Peers are told the running variant's VRAM, not the full model's.
func TestTelemetryReportsVariantVram(t *testing.T) {
	r, _ := variantRouter(t, stanzaYAML("busy", 16000, "1"))
	mustLoad(t, r, "busy")
	r.holdOccupancy("busy")
	defer r.releaseOccupancy(Target{Local: "busy"})
	mustLoad(t, r, "m")
	for _, lm := range r.TelemetrySnapshot().LoadedModels {
		if lm.ID == "m" && lm.VramMB != 12000 {
			t.Fatalf("telemetry vram_mb = %d, want the variant's 12000", lm.VramMB)
		}
	}
}
