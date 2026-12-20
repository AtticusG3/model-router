package router

import (
	"sort"
	"time"

	"model-router/internal/config"
)

// openActivityStore attaches the configured on-disk history, if any. A store
// that cannot be opened is logged and Activity stays in memory: history is a
// convenience, not a reason to refuse to serve. Start-up only; a reload does
// not move it.
func (r *Router) openActivityStore(c *config.ActivityStore) {
	if c == nil || r.activity == nil {
		return
	}
	s, err := openActivityStore(c, r.logger.Warnf)
	if err != nil {
		r.logger.Warnf("activity store %s: %v; Activity is kept in memory only", c.Path, err)
		return
	}
	r.activity.attachStore(s)
	r.logger.Infof("activity store %s: restored %d rows", c.Path, len(r.activity.List()))
}

// attachStore restores the newest rows from s into the ring, rebuilds the
// chart totals from every stored row, and writes new rows to s from now on.
// Ids continue after the highest stored id, so a restored row keeps its id.
func (a *ActivityLog) attachStore(s *activityStore) {
	rows := s.load()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.store = s
	for _, l := range rows {
		a.series.add(*l.E)
		a.nextID = max(a.nextID, l.E.ID)
	}
	if len(rows) > maxActivityEntries {
		rows = rows[len(rows)-maxActivityEntries:]
	}
	for _, l := range rows {
		e := *l.E
		e.HasCapture = false
		if l.C != nil {
			size := len(l.C.ReqBody) + len(l.C.RespBody) + len(l.Blob)
			for a.captureSz+size > maxCaptureBytes && len(a.captures) > 0 {
				a.dropOldestCapture()
			}
			if a.captureSz+size <= maxCaptureBytes {
				e.HasCapture = true
				a.captures[e.ID] = storedCapture{cap: *l.C, blob: l.Blob, blobType: l.BlobType, size: size}
				a.captureSz += size
			}
		}
		a.entries = append(a.entries, e)
	}
}

// DeleteCapture forgets the capture of row id, in memory and in the store.
// The row itself stays. False when the row has no capture.
func (a *ActivityLog) DeleteCapture(id int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	sc, ok := a.captures[id]
	if !ok {
		return false
	}
	a.captureSz -= sc.size
	delete(a.captures, id)
	for i := range a.entries {
		if a.entries[i].ID == id {
			a.entries[i].HasCapture = false
		}
	}
	if a.store != nil {
		a.store.append(storeLine{Del: id})
	}
	return true
}

// Series returns hourly chart totals from since onward, oldest first.
func (a *ActivityLog) Series(since time.Time) []SeriesBucket {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.series.since(since)
}

// SeriesBucket is one hour of one model's finished requests.
type SeriesBucket struct {
	Hour             time.Time `json:"hour"`
	Model            string    `json:"model"`
	Requests         int       `json:"requests"`
	Errors           int       `json:"errors"`
	PromptTokens     int       `json:"prompt_tokens"`
	CompletionTokens int       `json:"completion_tokens"`
	// QueueMs, PrefillMs and DecodeMs are summed over the Timed requests that
	// reported upstream timings; divide by Timed for a mean. Queue is time to
	// first token less prefill: waiting for admission, a model load and the
	// backend's own queue.
	Timed     int     `json:"timed"`
	QueueMs   float64 `json:"queue_ms"`
	PrefillMs float64 `json:"prefill_ms"`
	DecodeMs  float64 `json:"decode_ms"`
}

// seriesKeep bounds the totals kept in memory: the store's default age.
const seriesKeep = 14 * 24 * time.Hour

type seriesKey struct {
	hour  int64
	model string
}

type activitySeries struct {
	b map[seriesKey]*SeriesBucket
}

func newActivitySeries() *activitySeries {
	return &activitySeries{b: map[seriesKey]*SeriesBucket{}}
}

// add counts one finished row. Media and voice admin rows have no tokens to
// chart but still count as requests and errors.
func (s *activitySeries) add(e ActivityEntry) {
	if s == nil || e.Timestamp.IsZero() {
		return
	}
	h := e.Timestamp.UTC().Truncate(time.Hour)
	k := seriesKey{h.Unix(), e.Model}
	b := s.b[k]
	if b == nil {
		b = &SeriesBucket{Hour: h, Model: e.Model}
		s.b[k] = b
		s.prune(h)
	}
	b.Requests++
	if e.Status >= 400 {
		b.Errors++
	}
	b.PromptTokens += e.Tokens.PromptTokens
	b.CompletionTokens += e.Tokens.CompletionTokens
	if q, p, d, ok := phases(e); ok {
		b.Timed++
		b.QueueMs += q
		b.PrefillMs += p
		b.DecodeMs += d
	}
}

// phases splits a row's time into queue, prefill and decode, in ms. ok is
// false when the upstream reported no prefill timing.
func phases(e ActivityEntry) (queue, prefill, decode float64, ok bool) {
	prefill = e.Tokens.PromptMs
	if prefill <= 0 {
		return 0, 0, 0, false
	}
	if _, sec := decodePhase(e.Tokens); sec > 0 {
		decode = sec * 1000
	}
	if e.TTFTMs > 0 {
		queue = max(0, float64(e.TTFTMs)-prefill)
	}
	return queue, prefill, decode, true
}

// prune drops buckets older than seriesKeep before newest.
func (s *activitySeries) prune(newest time.Time) {
	cut := newest.Add(-seriesKeep).Unix()
	for k := range s.b {
		if k.hour < cut {
			delete(s.b, k)
		}
	}
}

func (s *activitySeries) since(t time.Time) []SeriesBucket {
	cut := t.UTC().Truncate(time.Hour)
	out := []SeriesBucket{}
	for _, b := range s.b {
		if !b.Hour.Before(cut) {
			out = append(out, *b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Hour.Equal(out[j].Hour) {
			return out[i].Hour.Before(out[j].Hour)
		}
		return out[i].Model < out[j].Model
	})
	return out
}

// Stored reports whether finished rows are also written to the on-disk store.
func (a *ActivityLog) Stored() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.store != nil
}
