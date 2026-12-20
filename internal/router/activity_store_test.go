package router

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"model-router/internal/config"
)

// storeCfg points activity.store at a temp file.
func storeCfg(t *testing.T, extra string) (*config.Config, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "activity", "log.jsonl")
	cfg, err := config.Parse([]byte(fmt.Sprintf("activity:\n  store: {path: %q}\n%s", path, extra)))
	if err != nil {
		t.Fatal(err)
	}
	return cfg, path
}

func chatRow(id int, ts time.Time, model, prompt string) (ActivityEntry, ActivityCapture) {
	e := ActivityEntry{
		ID: id, Timestamp: ts, Model: model, Method: "POST", Path: "/v1/chat/completions", Status: 200,
		DurationMs: 900, TTFTMs: 300,
		Tokens: TokenStats{PromptTokens: 40, CompletionTokens: 20, PromptMs: 100, PredictedMs: 500},
	}
	c := ActivityCapture{
		ReqBody:  `{"messages":[{"role":"user","content":"` + prompt + `"}]}`,
		RespBody: `{"choices":[{"message":{"content":"ok"}}]}`,
	}
	return e, c
}

// Rows and captures written before a restart are back after it, ids continue
// after the last stored one, and the chart totals include the old rows.
func TestActivityStoreRestoresAfterRestart(t *testing.T) {
	cfg, path := storeCfg(t, "")
	r := New(cfg, NewLogger(io.Discard, false), "n")
	now := time.Now()
	for i := 1; i <= 3; i++ {
		e, c := chatRow(0, now, "m", fmt.Sprintf("prompt-%d", i))
		r.activity.record(e, c, []byte{1, 2, 3}, "image/jpeg", [2][]preview{})
	}
	r.activity.store.close()
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("store file %v mode %v, want 0600", err, fi)
	}

	r2 := New(cfg, NewLogger(io.Discard, false), "n")
	rows := r2.activity.List()
	if len(rows) != 3 || rows[0].ID != 3 || !rows[0].HasCapture {
		t.Fatalf("restored rows = %+v", rows)
	}
	c, ok := r2.activity.Capture(2)
	if !ok || !strings.Contains(c.ReqBody, "prompt-2") {
		t.Fatalf("restored capture 2 = %+v %v", c, ok)
	}
	if b, ct, ok := r2.activity.Blob(1); !ok || ct != "image/jpeg" || !bytes.Equal(b, []byte{1, 2, 3}) {
		t.Fatalf("restored blob = %v %q %v", b, ct, ok)
	}
	if e := r2.activity.begin(InProgressEntry{}); e.ID != 4 {
		t.Fatalf("next id after restore = %d, want 4", e.ID)
	}
	s := r2.activity.Series(now.Add(-time.Hour))
	if len(s) != 1 || s[0].Requests != 3 || s[0].CompletionTokens != 60 {
		t.Fatalf("series after restore = %+v", s)
	}
}

// The ring holds the newest 200 rows after a restart even when more are stored.
func TestActivityStoreRestoresNewestRing(t *testing.T) {
	cfg, _ := storeCfg(t, "")
	r := New(cfg, NewLogger(io.Discard, false), "n")
	for range maxActivityEntries + 25 {
		e, _ := chatRow(0, time.Now(), "m", "x")
		r.activity.record(e, ActivityCapture{}, nil, "", [2][]preview{})
	}
	r.activity.store.close()
	r2 := New(cfg, NewLogger(io.Discard, false), "n")
	rows := r2.activity.List()
	if len(rows) != maxActivityEntries || rows[0].ID != maxActivityEntries+25 || rows[len(rows)-1].ID != 26 {
		t.Fatalf("restored %d rows, newest %d oldest %d", len(rows), rows[0].ID, rows[len(rows)-1].ID)
	}
	if s := r2.activity.Series(time.Now().Add(-time.Hour)); s[0].Requests != maxActivityEntries+25 {
		t.Fatalf("series counts %d, want every stored row", s[0].Requests)
	}
}

// Rows older than max_age_days are not restored.
func TestActivityStoreDropsOldRows(t *testing.T) {
	cfg, _ := storeCfg(t, "")
	r := New(cfg, NewLogger(io.Discard, false), "n")
	old, _ := chatRow(0, time.Now().Add(-15*24*time.Hour), "m", "old")
	fresh, _ := chatRow(0, time.Now(), "m", "fresh")
	r.activity.record(old, ActivityCapture{}, nil, "", [2][]preview{})
	r.activity.record(fresh, ActivityCapture{}, nil, "", [2][]preview{})
	r.activity.store.close()
	rows := New(cfg, NewLogger(io.Discard, false), "n").activity.List()
	if len(rows) != 1 || rows[0].ID != 2 {
		t.Fatalf("restored = %+v, want only the fresh row", rows)
	}
}

// The store rotates at a segment and drops the oldest files over the cap; the
// live file is never removed.
func TestActivityStoreRotatesAndPrunes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	s, err := openActivityStore(&config.ActivityStore{Path: path, MaxMB: 1, MaxAgeDays: 14}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.segment = 64 << 10
	s.maxSize = 256 << 10
	big := strings.Repeat("x", 8<<10)
	for i := 1; i <= 200; i++ {
		e, c := chatRow(i, time.Now(), "m", big)
		s.append(storeLine{E: &e, C: &c})
	}
	var total int64
	files := s.files()
	for _, f := range files {
		fi, err := os.Stat(f)
		if err != nil {
			t.Fatal(err)
		}
		total += fi.Size()
	}
	if len(files) < 2 || total > s.maxSize+s.segment {
		t.Fatalf("%d files, %d bytes: want rotation and the total near the %d cap", len(files), total, s.maxSize)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("live file removed: %v", err)
	}
	rows := s.load()
	if len(rows) == 0 || rows[len(rows)-1].E.ID != 200 || rows[0].E.ID == 1 {
		t.Fatalf("after pruning rows run %d..%d, want the oldest gone and the newest kept", rows[0].E.ID, rows[len(rows)-1].E.ID)
	}
}

// A line cut short by a crash is skipped; the rows around it load.
func TestActivityStoreSkipsBrokenLine(t *testing.T) {
	cfg, path := storeCfg(t, "")
	r := New(cfg, NewLogger(io.Discard, false), "n")
	e, _ := chatRow(0, time.Now(), "m", "a")
	r.activity.record(e, ActivityCapture{}, nil, "", [2][]preview{})
	r.activity.store.close()
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"e":{"id":9,"timest` + "\n")
	f.Close()
	r2 := New(cfg, NewLogger(io.Discard, false), "n")
	e2, _ := chatRow(0, time.Now(), "m", "b")
	r2.activity.record(e2, ActivityCapture{}, nil, "", [2][]preview{})
	r2.activity.store.close()
	rows := New(cfg, NewLogger(io.Discard, false), "n").activity.List()
	if len(rows) != 2 || rows[0].ID != 2 {
		t.Fatalf("rows = %+v", rows)
	}
}

// DELETE /_router/activity/{id} drops one capture, keeps the row, and the
// capture stays gone after a restart.
func TestActivityDeleteCapture(t *testing.T) {
	cfg, _ := storeCfg(t, "")
	r := New(cfg, NewLogger(io.Discard, false), "n")
	h := NewHandler(r, NewLogger(io.Discard, false))
	for i := 1; i <= 2; i++ {
		e, c := chatRow(0, time.Now(), "m", fmt.Sprintf("p%d", i))
		r.activity.record(e, c, nil, "", [2][]preview{})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/_router/activity/1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/_router/activity/1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second delete = %d, want 404", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/_router/activity/1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("get deleted capture = %d, want 404", rec.Code)
	}
	r.activity.store.close()
	r2 := New(cfg, NewLogger(io.Discard, false), "n")
	rows := r2.activity.List()
	if len(rows) != 2 || rows[1].HasCapture || !rows[0].HasCapture {
		t.Fatalf("after restart rows = %+v, want row 1 kept without its capture", rows)
	}
	if _, ok := r2.activity.Capture(1); ok {
		t.Fatal("deleted capture came back after restart")
	}
}

// With no store configured nothing is written and Activity works as before.
func TestActivityStoreOffByDefault(t *testing.T) {
	cfg, err := config.Parse([]byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Activity.Store != nil {
		t.Fatal("store on by default")
	}
	r := New(cfg, NewLogger(io.Discard, false), "n")
	if r.activity.store != nil {
		t.Fatal("router opened a store with none configured")
	}
}

// The series endpoint sums requests, errors, tokens and phases per hour and model.
func TestActivitySeriesEndpoint(t *testing.T) {
	cfg, _ := config.Parse([]byte("{}"))
	r := New(cfg, NewLogger(io.Discard, false), "n")
	h := NewHandler(r, NewLogger(io.Discard, false))
	now := time.Now()
	for i, st := range []int{200, 200, 503} {
		e, _ := chatRow(0, now, "m", "x")
		e.Status = st
		if i == 2 {
			e.Tokens = TokenStats{}
		}
		r.activity.record(e, ActivityCapture{}, nil, "", [2][]preview{})
	}
	other, _ := chatRow(0, now.Add(-3*time.Hour), "other", "x")
	r.activity.record(other, ActivityCapture{}, nil, "", [2][]preview{})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/_router/activity/series?hours=2", nil))
	var got struct {
		Buckets []SeriesBucket `json:"buckets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Buckets) != 1 {
		t.Fatalf("buckets = %+v, want only this hour's model m", got.Buckets)
	}
	b := got.Buckets[0]
	if b.Model != "m" || b.Requests != 3 || b.Errors != 1 || b.PromptTokens != 80 || b.Timed != 2 ||
		b.PrefillMs != 200 || b.DecodeMs != 1000 || b.QueueMs != 400 {
		t.Fatalf("bucket = %+v", b)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/_router/activity/series?hours=0", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("hours=0 status = %d", rec.Code)
	}
}

// A store whose directory cannot be created leaves Activity in memory.
func TestActivityStoreOpenFailureKeepsMemory(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, nil, 0o600)
	cfg, err := config.Parse([]byte(fmt.Sprintf("activity:\n  store: {path: %q}\n", filepath.Join(blocker, "sub", "log.jsonl"))))
	if err != nil {
		t.Fatal(err)
	}
	r := New(cfg, NewLogger(io.Discard, false), "n")
	if r.activity.store != nil {
		t.Fatal("store attached despite open failure")
	}
	e, _ := chatRow(0, time.Now(), "m", "x")
	r.activity.record(e, ActivityCapture{}, nil, "", [2][]preview{})
	if len(r.activity.List()) != 1 {
		t.Fatal("in-memory Activity broken")
	}
}

// The history charts, per-model table and Delete capture work under the real UI script.
func TestEmbeddedUIActivityHistory(t *testing.T) {
	runUIScript(t, "activity_history_test.js")
}

// The Activity page says where history is kept, and the store adds no
// browser storage.
func TestEmbeddedUIActivityStoredHint(t *testing.T) {
	for _, want := range []string{"kept on disk on this node", "in-memory on this node", `id="capture-delete"`, `id="hist-tok"`} {
		if !strings.Contains(uiAppJS+webUIHTML, want) {
			t.Errorf("UI lacks %q", want)
		}
	}
	// #254 allows two theme and FX keys; Activity itself stores nothing in the browser.
	if strings.Contains(uiAppJS, "indexedDB") || strings.Count(uiAppJS, "localStorage.") != 2 {
		t.Error("app.js browser storage grew beyond the theme and FX keys")
	}
}
