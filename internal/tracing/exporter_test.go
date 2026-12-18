package tracing

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type nopLog struct{}

func (nopLog) Infof(string, ...any)  {}
func (nopLog) Errorf(string, ...any) {}

// receiver is a fake OTLP/HTTP collector.
type receiver struct {
	mu      sync.Mutex
	bodies  [][]byte
	headers []http.Header
	status  int
}

func (rc *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	b, _ := io.ReadAll(req.Body)
	rc.mu.Lock()
	rc.bodies = append(rc.bodies, b)
	rc.headers = append(rc.headers, req.Header.Clone())
	code := rc.status
	rc.mu.Unlock()
	if code == 0 {
		code = http.StatusOK
	}
	w.WriteHeader(code)
}

func (rc *receiver) spans(t *testing.T) []map[string]any {
	t.Helper()
	rc.mu.Lock()
	defer rc.mu.Unlock()
	var out []map[string]any
	for _, b := range rc.bodies {
		var v struct {
			ResourceSpans []struct {
				ScopeSpans []struct {
					Spans []map[string]any `json:"spans"`
				} `json:"scopeSpans"`
			} `json:"resourceSpans"`
		}
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatalf("collector got invalid JSON: %v", err)
		}
		for _, rs := range v.ResourceSpans {
			for _, ss := range rs.ScopeSpans {
				out = append(out, ss.Spans...)
			}
		}
	}
	return out
}

func testSpan(name string) Item {
	return Item{Build: func() (Span, bool) {
		now := time.Now()
		return Span{TraceID: NewTraceID(), SpanID: NewSpanID(), Name: name, Kind: KindServer,
			Start: now.Add(-time.Second), End: now, StatusCode: StatusOK,
			Attrs: []Attr{String("s", "v"), Int("i", 7), Float("f", 1.5), Bool("b", true)}}, true
	}}
}

func TestExporterSendsOTLPJSON(t *testing.T) {
	rc := &receiver{}
	srv := httptest.NewServer(rc)
	defer srv.Close()
	e := New(Options{Endpoint: srv.URL + "/v1/traces", Headers: map[string]string{"Authorization": "Basic abc"},
		Resource: []Attr{String("service.name", "model-router")}, FlushInterval: 20 * time.Millisecond}, nopLog{})
	e.Enqueue(testSpan("one"))
	e.Enqueue(testSpan("two"))
	if err := e.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	spans := rc.spans(t)
	if len(spans) != 2 {
		t.Fatalf("spans = %d, want 2", len(spans))
	}
	if got := rc.headers[0].Get("Authorization"); got != "Basic abc" {
		t.Fatalf("auth header = %q", got)
	}
	if ct := rc.headers[0].Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type = %q", ct)
	}
	s := spans[0]
	if len(s["traceId"].(string)) != 32 || len(s["spanId"].(string)) != 16 {
		t.Fatalf("ids = %v / %v", s["traceId"], s["spanId"])
	}
	if _, ok := s["startTimeUnixNano"].(string); !ok {
		t.Fatalf("startTimeUnixNano must be a string: %T", s["startTimeUnixNano"])
	}
	raw, _ := json.Marshal(s["attributes"])
	for _, want := range []string{`"intValue":"7"`, `"doubleValue":1.5`, `"boolValue":true`, `"stringValue":"v"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("attributes %s missing %s", raw, want)
		}
	}
	if ex, dr, _ := e.Stats(); ex != 2 || dr != 0 {
		t.Fatalf("exported=%d dropped=%d", ex, dr)
	}
}

func TestExporterCollectorErrorDropsAndCounts(t *testing.T) {
	rc := &receiver{status: http.StatusUnauthorized}
	srv := httptest.NewServer(rc)
	defer srv.Close()
	e := New(Options{Endpoint: srv.URL, FlushInterval: 10 * time.Millisecond}, nopLog{})
	e.Enqueue(testSpan("x"))
	_ = e.Shutdown(context.Background())
	if ex, dr, f := e.Stats(); ex != 0 || dr != 1 || f != 1 {
		t.Fatalf("exported=%d dropped=%d failures=%d", ex, dr, f)
	}
}

func TestExporterUnreachableCollectorNeverBlocks(t *testing.T) {
	// A listener that accepts and never answers: the worst case for latency.
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Read the body first: net/http only notices a client hang-up once
		// the body is consumed, and Close waits for this handler.
		_, _ = io.ReadAll(r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer hang.Close()
	e := New(Options{Endpoint: hang.URL, QueueSize: 4, BatchSize: 1, FlushInterval: time.Millisecond,
		ExportTimeout: 200 * time.Millisecond}, nopLog{})
	start := time.Now()
	for i := 0; i < 1000; i++ {
		e.Enqueue(testSpan("x"))
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("1000 enqueues took %v; Enqueue must not block", d)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = e.Shutdown(ctx)
	_, dropped, _ := e.Stats()
	if dropped < 990 {
		t.Fatalf("dropped = %d, want nearly all 1000", dropped)
	}
	e.Enqueue(testSpan("after")) // after shutdown: counted, no panic
}

func TestExporterByteCapDrops(t *testing.T) {
	e := New(Options{Endpoint: "http://127.0.0.1:1", MaxQueuedBytes: 100, FlushInterval: time.Hour}, nopLog{})
	defer e.Shutdown(context.Background())
	it := testSpan("big")
	it.Bytes = 101
	e.Enqueue(it)
	if _, dr, _ := e.Stats(); dr != 1 {
		t.Fatalf("dropped = %d, want 1", dr)
	}
}

func TestExporterBuilderPanicIsDropped(t *testing.T) {
	rc := &receiver{}
	srv := httptest.NewServer(rc)
	defer srv.Close()
	e := New(Options{Endpoint: srv.URL}, nopLog{})
	e.Enqueue(Item{Build: func() (Span, bool) { panic("bad body") }})
	e.Enqueue(testSpan("ok"))
	_ = e.Shutdown(context.Background())
	if ex, dr, _ := e.Stats(); ex != 1 || dr != 1 {
		t.Fatalf("exported=%d dropped=%d", ex, dr)
	}
}

func TestNilExporterIsSafe(t *testing.T) {
	var e *Exporter
	e.Enqueue(testSpan("x"))
	_ = e.Shutdown(context.Background())
	if a, b, c := e.Stats(); a+b+c != 0 {
		t.Fatal("nil stats")
	}
}

func TestTraceparent(t *testing.T) {
	tr, sp := NewTraceID(), NewSpanID()
	gt, gs, ok := ParseTraceparent(Traceparent(tr, sp))
	if !ok || gt != tr || gs != sp {
		t.Fatalf("round trip failed")
	}
	for _, bad := range []string{"", "00-zz-xx-01", "00-00000000000000000000000000000000-0000000000000001-01",
		"ff-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331"} {
		if _, _, ok := ParseTraceparent(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}
