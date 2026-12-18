// Package tracing is a small OTLP/HTTP JSON trace exporter.
//
// It exists so the router can send one span per proxied request to an
// OpenTelemetry collector (Langfuse v4 takes OTLP/HTTP directly) without
// pulling in the OpenTelemetry Go SDK. The router stays dependency-free.
//
// The exporter never blocks or fails the request path: Enqueue is a
// non-blocking send onto a bounded queue, the expensive work (body parsing,
// JSON encoding, the HTTP POST) runs on one background goroutine, and every
// span that cannot be queued or delivered is counted as dropped.
package tracing

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Logger is the subset of the router logger the exporter uses.
type Logger interface {
	Infof(format string, args ...any)
	Errorf(format string, args ...any)
}

// Options configure an Exporter. Zero values take the defaults below.
type Options struct {
	// Endpoint is the full OTLP/HTTP traces URL, e.g.
	// http://langfuse:3000/api/public/otel/v1/traces.
	Endpoint string
	// Headers are sent with every export. They are never logged.
	Headers map[string]string
	// Resource attributes (service.name and friends).
	Resource []Attr
	// ScopeName names the instrumentation scope.
	ScopeName string

	QueueSize     int           // spans waiting to be built and sent; default 2048
	BatchSize     int           // spans per POST; default 256
	FlushInterval time.Duration // longest a queued span waits; default 2s
	ExportTimeout time.Duration // per POST; default 10s
	// MaxQueuedBytes caps the request/response bytes held by queued spans, so
	// a burst of large bodies cannot grow memory without bound. Default 64 MB.
	MaxQueuedBytes int64

	// Client is the HTTP client; nil builds one. Tests inject their own.
	Client *http.Client
}

const (
	defaultQueueSize      = 2048
	defaultBatchSize      = 256
	defaultFlushInterval  = 2 * time.Second
	defaultExportTimeout  = 10 * time.Second
	defaultMaxQueuedBytes = 64 << 20
	// errorLogEvery rate-limits export failure logs: a collector that is down
	// must not flood the router log.
	errorLogEvery = time.Minute
)

// Item is one queued span. Build runs on the exporter goroutine, so the
// request path only pays for the channel send. Bytes is what the item holds
// in memory, for the queue byte cap.
type Item struct {
	Build func() (Span, bool)
	Bytes int64
}

// Exporter batches spans and posts them as OTLP/HTTP JSON.
type Exporter struct {
	opts Options
	log  Logger

	queue  chan Item
	queued atomic.Int64 // bytes held by queued items

	exported atomic.Uint64
	dropped  atomic.Uint64
	failures atomic.Uint64 // failed POSTs (each drops its whole batch)

	stop     chan struct{}
	stopCtx  context.Context // Shutdown's ctx; set before stop closes
	done     chan struct{}
	stopOnce sync.Once
	closed   atomic.Bool

	lastErrLog time.Time // exporter goroutine only
}

// New starts an exporter. Call Shutdown to flush and stop it.
func New(opts Options, log Logger) *Exporter {
	if opts.QueueSize <= 0 {
		opts.QueueSize = defaultQueueSize
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = defaultBatchSize
	}
	if opts.FlushInterval <= 0 {
		opts.FlushInterval = defaultFlushInterval
	}
	if opts.ExportTimeout <= 0 {
		opts.ExportTimeout = defaultExportTimeout
	}
	if opts.MaxQueuedBytes <= 0 {
		opts.MaxQueuedBytes = defaultMaxQueuedBytes
	}
	if opts.ScopeName == "" {
		opts.ScopeName = "model-router"
	}
	if opts.Client == nil {
		opts.Client = &http.Client{}
	}
	e := &Exporter{
		opts:  opts,
		log:   log,
		queue: make(chan Item, opts.QueueSize),
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
	}
	go e.run()
	return e
}

// Enqueue queues one span without blocking. A full queue, a byte cap hit or
// a stopped exporter drops the span and counts it. Safe on a nil Exporter.
func (e *Exporter) Enqueue(it Item) {
	if e == nil {
		return
	}
	if e.closed.Load() {
		e.dropped.Add(1)
		return
	}
	if it.Bytes > 0 && e.queued.Add(it.Bytes) > e.opts.MaxQueuedBytes {
		e.queued.Add(-it.Bytes)
		e.dropped.Add(1)
		return
	}
	select {
	case e.queue <- it:
	default:
		e.queued.Add(-it.Bytes)
		e.dropped.Add(1)
	}
}

// Stats returns the spans exported, the spans dropped and the failed exports.
func (e *Exporter) Stats() (exported, dropped, failures uint64) {
	if e == nil {
		return 0, 0, 0
	}
	return e.exported.Load(), e.dropped.Load(), e.failures.Load()
}

// QueueLen is the number of spans waiting to be sent.
func (e *Exporter) QueueLen() int {
	if e == nil {
		return 0
	}
	return len(e.queue)
}

// Shutdown stops taking spans and sends what is queued, giving up at ctx's
// deadline. Spans still unsent then are counted as dropped.
func (e *Exporter) Shutdown(ctx context.Context) error {
	if e == nil {
		return nil
	}
	e.stopOnce.Do(func() {
		e.closed.Store(true)
		e.stopCtx = ctx
		close(e.stop)
	})
	select {
	case <-e.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *Exporter) run() {
	defer close(e.done)
	tick := time.NewTicker(e.opts.FlushInterval)
	defer tick.Stop()
	batch := make([]Span, 0, e.opts.BatchSize)
	flush := func(ctx context.Context) {
		if len(batch) == 0 {
			return
		}
		e.export(ctx, batch)
		batch = batch[:0]
	}
	take := func(it Item) {
		e.queued.Add(-it.Bytes)
		if sp, ok := e.build(it); ok {
			batch = append(batch, sp)
		}
	}
	for {
		select {
		case it := <-e.queue:
			take(it)
			if len(batch) >= e.opts.BatchSize {
				flush(context.Background())
			}
		case <-tick.C:
			flush(context.Background())
		case <-e.stop:
			// Drain what is queued now, then stop. Shutdown's ctx bounds the
			// whole drain: once it ends, an in-flight POST is cancelled and
			// every span not yet sent is counted as dropped.
			ctx := e.stopCtx
			for {
				if ctx.Err() != nil {
					e.dropped.Add(uint64(len(batch) + len(e.queue)))
					return
				}
				select {
				case it := <-e.queue:
					take(it)
					if len(batch) >= e.opts.BatchSize {
						flush(ctx)
					}
					continue
				default:
				}
				break
			}
			flush(ctx)
			return
		}
	}
}

// build runs an item's builder, turning a panic into a dropped span: a bad
// request body must not take the exporter goroutine down.
func (e *Exporter) build(it Item) (sp Span, ok bool) {
	defer func() {
		if rec := recover(); rec != nil {
			e.dropped.Add(1)
			ok = false
		}
	}()
	if it.Build == nil {
		return Span{}, false
	}
	return it.Build()
}

func (e *Exporter) export(parent context.Context, spans []Span) {
	body := encodeTraces(e.opts.Resource, e.opts.ScopeName, spans)
	ctx, cancel := context.WithTimeout(parent, e.opts.ExportTimeout)
	defer cancel()
	err := e.post(ctx, body)
	if err != nil {
		e.failures.Add(1)
		e.dropped.Add(uint64(len(spans)))
		if now := time.Now(); now.Sub(e.lastErrLog) >= errorLogEvery {
			e.lastErrLog = now
			e.log.Errorf("otel: export of %d spans failed, dropped: %v", len(spans), err)
		}
		return
	}
	e.exported.Add(uint64(len(spans)))
}

func (e *Exporter) post(ctx context.Context, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.opts.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, v := range e.opts.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.opts.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		// Status only: a collector error body can echo request headers.
		return fmt.Errorf("collector returned %s", resp.Status)
	}
	return nil
}

// TraceID is a W3C trace id; SpanID a W3C span id.
type (
	TraceID [16]byte
	SpanID  [8]byte
)

// IsZero reports an all-zero (invalid) id.
func (t TraceID) IsZero() bool { return t == TraceID{} }

// IsZero reports an all-zero (invalid) id.
func (s SpanID) IsZero() bool { return s == SpanID{} }

func (t TraceID) String() string { return hex.EncodeToString(t[:]) }
func (s SpanID) String() string  { return hex.EncodeToString(s[:]) }
