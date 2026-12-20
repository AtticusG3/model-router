package router

import (
	"cmp"
	"slices"
	"sync"
	"time"
)

const (
	maxActivityEntries = 200
	maxCaptureBody     = 256 * 1024
	// maxStatsTail is how much of a response past the capture clip is kept
	// for token parsing. The usage/timings chunk of a stream is last, so a
	// stream longer than maxCaptureBody (roughly 1k streamed tokens) lost its
	// token counts entirely before this tail existed.
	maxStatsTail    = 64 * 1024
	maxCaptureBytes = 8 * 1024 * 1024
	// maxImageBody is how much of an image-generation response is buffered, so
	// the thumbnail is decoded from the whole body, not the clipped capture.
	// Longer responses are captured truncated with no thumbnail.
	maxImageBody = 32 * 1024 * 1024
	// maxThumbEdge is the long edge of a stored thumbnail, in pixels.
	maxThumbEdge = 160
	// maxPreviewEdge is the long edge of a stored image preview, in pixels.
	maxPreviewEdge = 1024
	// maxDecodePixels caps the declared size of an image decoded for a
	// thumbnail or preview: a small file can declare dimensions that would
	// take gigabytes to decode.
	maxDecodePixels = 40_000_000
	// maxHashBytes is how much of an uncaptured media response is hashed for
	// the Activity row: an identity check, not a checksum of the whole body.
	maxHashBytes = 64 << 10

	// originLocal is the Origin of a request a client sent to this node.
	originLocal = "local"

	// maxInProgress caps the running requests listed in the Activity API and
	// telemetry; maxRecent is how many finished rows telemetry summarises.
	maxInProgress = 50
	maxRecent     = 20

	// voiceAdminKind is the MediaStats kind of a voice library write or delete.
	voiceAdminKind = "admin"
)

var sensitiveHeaders = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"cookie":              true,
	"set-cookie":          true,
	"x-api-key":           true,
	"x-auth-token":        true,
	"api-key":             true,
}

// previewSides are the {side} values of the image endpoint, by previews index.
var previewSides = []string{"req", "resp"}

// TokenStats is prompt/generation throughput parsed from an upstream body.
type TokenStats struct {
	PromptTokens     int     `json:"prompt_tokens,omitempty"`
	CachedTokens     int     `json:"cached_tokens,omitempty"`
	CompletionTokens int     `json:"completion_tokens,omitempty"`
	PromptPerSecond  float64 `json:"prompt_per_second,omitempty"`
	TokensPerSecond  float64 `json:"tokens_per_second,omitempty"`
	PromptMs         float64 `json:"prompt_ms,omitempty"`
	// PromptEvalTokens is timings.prompt_n: prompt tokens the engine actually
	// evaluated, which excludes prompt cache hits (timings.cache_n).
	PromptEvalTokens int `json:"prompt_eval_tokens,omitempty"`
	// PredictedMs is timings.predicted_ms: time spent decoding.
	PredictedMs float64 `json:"predicted_ms,omitempty"`
}

// ActivityEntry is one proxied generation (or other model) request.
type ActivityEntry struct {
	ID          int       `json:"id"`
	Timestamp   time.Time `json:"timestamp"`
	Model       string    `json:"model"`
	Target      string    `json:"target,omitempty"`
	Method      string    `json:"method"`
	Path        string    `json:"path"`
	Status      int       `json:"status"`
	ContentType string    `json:"content_type,omitempty"`
	DurationMs  int       `json:"duration_ms"`
	// TTFTMs is milliseconds from request start until the first generated
	// token is written downstream. A finished non-streaming body has no
	// earlier byte to stamp, so it falls back to timings.prompt_ms.
	TTFTMs     int        `json:"ttft_ms,omitempty"`
	Tokens     TokenStats `json:"tokens"`
	HasCapture bool       `json:"has_capture"`
	// RespBytes is the response body size when the body was not captured: a
	// media response keeps only the content type, byte count and BodyHash.
	RespBytes int64 `json:"resp_bytes,omitempty"`
	// BodyHash is a hexadecimal prefix of the media response body hash, so an
	// operator can tell two uncaptured responses apart.
	BodyHash string `json:"body_hash,omitempty"`
	// ThumbIssue says why an image response has no thumbnail — a decode or
	// size failure. Empty when the row is not an image request or a thumbnail
	// was stored, so operators can tell a failure from "not an image".
	ThumbIssue string `json:"thumb_issue,omitempty"`
	// Media replaces the token stats on an audio, video, realtime or voice
	// library row; nil on every other row.
	Media *MediaStats `json:"media,omitempty"`
	// Decision is set on a successful /v1/systemone row: the question count,
	// each answer and the lowest confidence. The row keeps its token stats.
	Decision *DecisionStats `json:"decision,omitempty"`
	// JobID and JobState are set on an async job's row, written when the job
	// ends: DurationMs then runs from submit to that end state.
	JobID    string `json:"job_id,omitempty"`
	JobState string `json:"job_state,omitempty"`
	// FromPeer is the node that proxied the request here, from its
	// X-Model-Router-Peer header; empty for a client request.
	FromPeer string `json:"from_peer,omitempty"`
	// Origin is who sent the request: originLocal for a client of this node,
	// else the sending peer (FromPeer, or the peer whose telemetry it came from).
	Origin string `json:"origin"`
	// NoCapture is set when activity.no_capture matched the caller: no body,
	// prompt preview, transcript or answer was kept for this row.
	NoCapture bool `json:"no_capture,omitempty"`
}

// InProgressEntry is a logged request that has started and not yet finished.
// ID is the Activity id its finished row will get; with the telemetry's node
// it keys the request across the mesh.
type InProgressEntry struct {
	ID       int       `json:"id"`
	Model    string    `json:"model"`
	Target   string    `json:"target,omitempty"`
	Method   string    `json:"method"`
	Path     string    `json:"path"`
	Started  time.Time `json:"started"`
	FromPeer string    `json:"from_peer,omitempty"`
	Origin   string    `json:"origin"`
	TTFTMs   int       `json:"ttft_ms,omitempty"`
	// Tokens is the streamed chunks so far, about one per generated token.
	Tokens int `json:"tokens,omitempty"`
	// Prompt is the first 120 characters of the prompt or last message.
	Prompt string `json:"prompt,omitempty"`
}

// RecentEntry summarises a finished Activity row for peers, so a request they
// saw in progress can be shown as finished.
type RecentEntry struct {
	ID         int    `json:"id"`
	Model      string `json:"model"`
	Path       string `json:"path"`
	Status     int    `json:"status"`
	DurationMs int    `json:"duration_ms"`
	Tokens     int    `json:"tokens,omitempty"`
	Target     string `json:"target,omitempty"`
	FromPeer   string `json:"from_peer,omitempty"`
	Origin     string `json:"origin"`
}

// MediaStats summarises a media row. Kind is the api_type the path serves
// (speech, transcription, video, audio_gen, realtime) or "admin" for a voice
// library change; only the fields of that kind are set.
type MediaStats struct {
	Kind string `json:"kind"`
	// Seconds is the media length: speech audio out, transcribed audio in
	// (when the backend reports it), the job's requested duration, or the
	// realtime session length.
	Seconds    float64 `json:"seconds,omitempty"`
	InputChars int     `json:"input_chars,omitempty"`
	Voice      string  `json:"voice,omitempty"`
	// Playable is true when the whole audio response fitted the capture cap
	// and is served from /_router/activity/{id}/audio.
	Playable    bool   `json:"playable,omitempty"`
	FileName    string `json:"file_name,omitempty"`
	InputBytes  int64  `json:"input_bytes,omitempty"`
	OutputChars int    `json:"output_chars,omitempty"`
	Language    string `json:"language,omitempty"`
	// Text is the first 200 characters of a transcript.
	Text      string `json:"text,omitempty"`
	JobID     string `json:"job_id,omitempty"`
	State     string `json:"state,omitempty"`
	FramesIn  int    `json:"frames_in,omitempty"`
	FramesOut int    `json:"frames_out,omitempty"`
	CloseCode int    `json:"close_code,omitempty"`
}

// ActivityCapture is the request/response pair for one activity id.
type ActivityCapture struct {
	ID          int                 `json:"id"`
	ReqHeaders  map[string][]string `json:"req_headers"`
	ReqBody     string              `json:"req_body"`
	RespHeaders map[string][]string `json:"resp_headers"`
	RespBody    string              `json:"resp_body"`
	// Truncated is set only when a body had to be cut as raw bytes.
	Truncated bool `json:"truncated"`
	// ClippedFields names the JSON fields shortened to fit the capture, such as
	// "request.messages[3].content" or "response.images[0]"; the bodies still parse.
	ClippedFields []string `json:"clipped_fields,omitempty"`
	// Notes are what an image_pipeline step changed, such as a rewritten
	// prompt. The request body above stays the client's original.
	Notes []string `json:"notes,omitempty"`
}

// storedCapture holds the capture and one optional blob served beside it: an
// image thumbnail (JPEG) or a whole speech response that fitted the cap.
type storedCapture struct {
	cap      ActivityCapture
	blob     []byte
	blobType string
	// previews are the request [0] and response [1] images, numbered as the
	// capture's "[image n: …]" placeholders; prevSz is their share of size.
	previews [2][]preview
	prevSz   int
	size     int
}

// preview is one stored image, served at /_router/activity/{id}/image/{side}/{n}.
type preview struct {
	data []byte
	ct   string
}

// ActivityLog is an in-memory ring of recent proxied requests plus capped
// request/response captures for the operator Activity page.
type ActivityLog struct {
	mu        sync.Mutex
	nextID    int
	entries   []ActivityEntry
	captures  map[int]storedCapture
	captureSz int
	running   map[int]*InProgressEntry
	subs      map[chan ActivityEntry]struct{}
	// store is the on-disk history (activity.store); nil keeps memory only.
	store *activityStore
	// series is the hourly totals behind the Activity charts.
	series *activitySeries
}

func NewActivityLog() *ActivityLog {
	return &ActivityLog{
		captures: map[int]storedCapture{},
		running:  map[int]*InProgressEntry{},
		subs:     map[chan ActivityEntry]struct{}{},
		series:   newActivitySeries(),
	}
}

// snapshotLocked returns up to limit newest-first copies of recorded rows.
// Caller holds a.mu.
func (a *ActivityLog) snapshotLocked(limit int) []ActivityEntry {
	n := len(a.entries)
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]ActivityEntry, n)
	for i := range n {
		out[i] = a.entries[len(a.entries)-1-i]
	}
	return out
}

// Subscribe returns the rows List would return plus a channel of rows recorded
// after them. The channel is closed when cancel runs or when the subscriber
// falls behind; record never waits on a reader.
func (a *ActivityLog) Subscribe() (rows []ActivityEntry, live <-chan ActivityEntry, cancel func()) {
	ch := make(chan ActivityEntry, 32)
	a.mu.Lock()
	defer a.mu.Unlock()
	// Read the rows under the lock that registers ch, so no row lands in neither.
	rows = a.snapshotLocked(0)
	a.subs[ch] = struct{}{}
	return rows, ch, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.dropSub(ch)
	}
}

// dropSub closes ch once; the caller holds a.mu.
func (a *ActivityLog) dropSub(ch chan ActivityEntry) {
	if _, ok := a.subs[ch]; ok {
		delete(a.subs, ch)
		close(ch)
	}
}

// begin registers a running request and reserves the Activity id its row
// will be written under.
func (a *ActivityLog) begin(e InProgressEntry) *InProgressEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nextID++
	e.ID = a.nextID
	e.Origin = cmp.Or(e.FromPeer, originLocal)
	a.running[e.ID] = &e
	return &e
}

// end drops a running request; it is safe to call after record already did.
func (a *ActivityLog) end(id int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.running, id)
}

// update changes a running entry under the log's lock.
func (a *ActivityLog) update(e *InProgressEntry, f func(*InProgressEntry)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f(e)
}

// InProgress returns newest-first copies of the running requests, capped at
// maxInProgress.
func (a *ActivityLog) InProgress() []InProgressEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]InProgressEntry, 0, len(a.running))
	for _, e := range a.running {
		out = append(out, *e)
	}
	slices.SortFunc(out, func(x, y InProgressEntry) int { return y.ID - x.ID })
	return out[:min(len(out), maxInProgress)]
}

// Recent summarises the newest maxRecent finished rows.
func (a *ActivityLog) Recent() []RecentEntry {
	a.mu.Lock()
	rows := a.snapshotLocked(maxRecent)
	a.mu.Unlock()
	out := make([]RecentEntry, 0, len(rows))
	for _, e := range rows {
		out = append(out, RecentEntry{
			ID: e.ID, Model: e.Model, Path: e.Path, Status: e.Status, DurationMs: e.DurationMs,
			Tokens: e.Tokens.CompletionTokens, Target: e.Target, FromPeer: e.FromPeer, Origin: e.Origin,
		})
	}
	return out
}

// List returns newest-first copies of recent activity rows.
func (a *ActivityLog) List() []ActivityEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.snapshotLocked(0)
}

// Capture returns a copy of the stored request/response for id.
func (a *ActivityLog) Capture(id int) (ActivityCapture, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	sc, ok := a.captures[id]
	if !ok {
		return ActivityCapture{}, false
	}
	return sc.cap, true
}

// Blob returns the thumbnail or audio kept for id, with its content type.
func (a *ActivityLog) Blob(id int) ([]byte, string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	sc, ok := a.captures[id]
	if !ok || len(sc.blob) == 0 {
		return nil, "", false
	}
	return sc.blob, sc.blobType, true
}

// Preview returns image n of a capture's request (side 0) or response (side 1).
func (a *ActivityLog) Preview(id, side, n int) ([]byte, string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	sc, ok := a.captures[id]
	if !ok || side < 0 || side >= len(sc.previews) {
		return nil, "", false
	}
	ps := sc.previews[side]
	if n < 0 || n >= len(ps) || len(ps[n].data) == 0 {
		return nil, "", false
	}
	return ps[n].data, ps[n].ct, true
}

// dropOldestPreviews frees the previews of the oldest capture that has any;
// false when none does.
func (a *ActivityLog) dropOldestPreviews() bool {
	for _, e := range a.entries {
		if sc, ok := a.captures[e.ID]; ok && sc.prevSz > 0 {
			a.captureSz -= sc.prevSz
			sc.size -= sc.prevSz
			sc.previews, sc.prevSz = [2][]preview{}, 0
			a.captures[e.ID] = sc
			return true
		}
	}
	return false
}

func (a *ActivityLog) dropOldestCapture() {
	if len(a.captures) == 0 {
		return
	}
	for i := range a.entries {
		id := a.entries[i].ID
		if sc, ok := a.captures[id]; ok {
			a.captureSz -= sc.size
			delete(a.captures, id)
			a.entries[i].HasCapture = false
			return
		}
	}
	for id, sc := range a.captures {
		a.captureSz -= sc.size
		delete(a.captures, id)
		return
	}
}

// record appends a finished row and stores its capture, blob and image
// previews within maxCaptureBytes, shedding older rows' previews first and
// older captures after that.
func (a *ActivityLog) record(entry ActivityEntry, cap ActivityCapture, blob []byte, blobType string, previews [2][]preview) ActivityEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	// A proxied row reserved its id when the request began; a job row has none.
	if entry.ID == 0 {
		a.nextID++
		entry.ID = a.nextID
	}
	entry.Origin = cmp.Or(entry.FromPeer, originLocal)
	// The finished row replaces the running entry under the same lock.
	delete(a.running, entry.ID)
	cap.ID = entry.ID
	size := len(cap.ReqBody) + len(cap.RespBody) + len(blob)
	prevSz := 0
	for _, ps := range previews {
		for _, p := range ps {
			prevSz += len(p.data)
		}
	}
	// A row's own previews never cost it its capture.
	if size+prevSz > maxCaptureBytes {
		previews, prevSz = [2][]preview{}, 0
	}
	size += prevSz
	for a.captureSz+size > maxCaptureBytes && len(a.captures) > 0 {
		if !a.dropOldestPreviews() {
			a.dropOldestCapture()
		}
	}
	// A capture worth keeping holds bytes or flags a truncated request: an
	// undrained upload with an empty response must still be visible as partial,
	// not dropped as an empty capture.
	if (size > 0 || cap.Truncated) && a.captureSz+size <= maxCaptureBytes {
		entry.HasCapture = true
		a.captures[entry.ID] = storedCapture{cap: cap, blob: blob, blobType: blobType, previews: previews, prevSz: prevSz, size: size}
		a.captureSz += size
	}
	a.entries = append(a.entries, entry)
	a.series.add(entry)
	if a.store != nil {
		l := storeLine{E: &entry}
		if entry.HasCapture {
			c := cap
			l.C, l.Blob, l.BlobType = &c, blob, blobType
		}
		a.store.append(l)
	}
	if len(a.entries) > maxActivityEntries {
		evicted := a.entries[0]
		a.entries = a.entries[1:]
		if sc, ok := a.captures[evicted.ID]; ok {
			a.captureSz -= sc.size
			delete(a.captures, evicted.ID)
		}
	}
	for ch := range a.subs {
		select {
		case ch <- entry:
		default:
			// A full buffer means a stalled reader: close it so it reconnects
			// for a fresh snapshot instead of silently missing rows.
			a.dropSub(ch)
		}
	}
	return entry
}
