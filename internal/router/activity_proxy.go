package router

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"model-router/internal/config"
)

// generationPathSuffixes is the allow-list of POST endpoints that run a model.
// Anything else (metrics, assets, /mcp, /props, /slots, tokenize) stays out of
// the activity ring by default. A new entry also needs a group in
// ACT_PATH_GROUP (ui/app.js) for the Activity filter; ui_test.go checks it.
var generationPathSuffixes = []string{
	"/chat/completions", "/completions", "/completion", "/infill",
	"/embeddings", "/embedding", "/responses", "/messages",
	"/rerank", "/reranking",
	"/images/generations", "/images/edits", "/images/variations",
	"/audio/speech", "/audio/transcriptions", "/audio/translations",
	"/audio/speech/batch", "/audio/generations", "/videos",
	"/txt2img", "/img2img", "/systemone",
}

// isVoiceAdmin reports whether a request writes to or deletes from the voice
// library; it gets an admin row rather than a generation row.
func isVoiceAdmin(method, path string) bool {
	return (method == http.MethodPost && strings.HasSuffix(path, "/audio/voices")) ||
		(method == http.MethodDelete && strings.Contains(path, "/audio/voices/"))
}

// isGenerationRequest reports whether a proxied request is a generation or
// inference call that belongs in the activity log.
func isGenerationRequest(method, path string) bool {
	if method != http.MethodPost {
		return false
	}
	for _, suffix := range generationPathSuffixes {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

// imagePathSuffixes are the generation endpoints whose response body carries a
// rendered image; their responses get the extra buffer for a thumbnail.
var imagePathSuffixes = []string{
	"/images/generations", "/images/edits", "/images/variations",
	"/txt2img", "/img2img",
}

// isImageRequest reports whether a proxied request renders an image.
func isImageRequest(path string) bool {
	for _, suffix := range imagePathSuffixes {
		if strings.HasSuffix(path, suffix) {
			return true
		}
	}
	return false
}

// pathAPIType is the api_type a request path serves, "" when none.
func pathAPIType(path string) string {
	for _, m := range pathAPITypes {
		if strings.HasPrefix(path, m.prefix) {
			return m.apiType
		}
	}
	return ""
}

// fromPeer is the node that proxied req here. The header this router stamps
// on its own forward to a peer does not count: a peer-proxied request is never
// forwarded again, so a forward always began here.
func (r *Router) fromPeer(req *http.Request) string {
	if p := req.Header.Get("X-Model-Router-Peer"); p != r.node {
		return p
	}
	return ""
}

func copyHeaderMap(h http.Header) map[string][]string {
	out := make(map[string][]string, len(h))
	for k, vals := range h {
		if sensitiveHeaders[strings.ToLower(k)] {
			out[k] = []string{"[redacted]"}
			continue
		}
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[k] = cp
	}
	return out
}

// writeBounded appends up to limit total bytes into buf and returns any
// overflow slice that did not fit (nil when everything fit).
func writeBounded(buf *bytes.Buffer, p []byte, limit int) (overflow []byte) {
	remain := limit - buf.Len()
	switch {
	case remain <= 0:
		return p
	case len(p) > remain:
		buf.Write(p[:remain])
		return p[remain:]
	default:
		buf.Write(p)
		return nil
	}
}

type activityWriter struct {
	http.ResponseWriter
	status        int
	wroteHead     bool
	body          bytes.Buffer
	max           int
	truncated     bool
	started       time.Time
	ttftMs        int
	ttftSet       bool
	ttftPublished bool
	scan          bytes.Buffer
	// tail keeps the last maxStatsTail bytes written past max, so token
	// stats can still be parsed from a long stream's final chunk.
	tail bytes.Buffer
	// A media response (audio, video, octet-stream) is never captured as
	// text: only its byte count and a hash prefix are kept. keepMedia also
	// keeps up to maxCaptureBody bytes, so a short speech response can be replayed.
	media     bool
	keepMedia bool
	sniffed   string // body type sniffed when the head carried no Content-Type
	respBytes int64
	hash      hash.Hash
	hashed    int
	// ws is set once a websocket upgrade hijacks the connection.
	ws *wsConn
	// live is this request's in-progress entry, nil when it is not logged.
	live *InProgressEntry
	log  *ActivityLog
	// Precomputed request classification from wrapProxy.
	// noCap is set when activity.no_capture matched: no body is kept.
	noCap   bool
	isGen   bool
	isImg   bool
	isAdmin bool
	// trace is the request's span position, nil when it is not exported.
	trace *spanCtx
}

func (w *activityWriter) WriteHeader(code int) {
	// A forwarded interim response (100 Continue) is not the final head: pass
	// it through, but do not record it as the status or pick the body kind
	// from its empty headers.
	if code < 200 {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if w.wroteHead {
		return
	}
	w.wroteHead = true
	w.status = code
	w.media = isMediaResponse(w.Header().Get("Content-Type"))
	w.ResponseWriter.WriteHeader(code)
}

func (w *activityWriter) Write(p []byte) (int, error) {
	if !w.wroteHead {
		w.WriteHeader(http.StatusOK)
	}
	if w.sniffed == "" && len(p) > 0 && w.Header().Get("Content-Type") == "" {
		// No Content-Type on the head: net/http sniffs the first bytes for the
		// client, so pick the body kind from the same sniff.
		w.sniffed = http.DetectContentType(p)
		w.media = isMediaResponse(w.sniffed)
	}
	w.noteFirstToken(p)
	w.noteProgress(p)
	if w.media {
		w.captureMedia(p)
	}
	if !w.media || w.keepMedia {
		w.captureBody(p)
	}
	// No flush here: proxyTo's ReverseProxy (FlushInterval -1) already flushes
	// each chunk through Flush below.
	return w.ResponseWriter.Write(p)
}

// captureMedia counts the response bytes and hashes the first maxHashBytes,
// without holding the body.
func (w *activityWriter) captureMedia(p []byte) {
	w.respBytes += int64(len(p))
	if w.hashed >= maxHashBytes {
		return
	}
	n := min(maxHashBytes-w.hashed, len(p))
	if w.hash == nil {
		w.hash = sha256.New()
	}
	w.hash.Write(p[:n])
	w.hashed += n
}

// captureBody buffers the response, up to max, for the activity capture and
// thumbnail; recordProxy clips it to fit the ring.
func (w *activityWriter) captureBody(p []byte) {
	limit := w.max
	if w.media {
		// Kept audio is served whole, so it must already fit the capture.
		limit = min(limit, maxCaptureBody)
	}
	if overflow := writeBounded(&w.body, p, limit); overflow != nil {
		w.truncated = true
		w.keepTail(overflow)
	}
}

// keepTail appends bytes past the capture clip to the stats tail, keeping
// only the newest maxStatsTail bytes.
func (w *activityWriter) keepTail(p []byte) {
	w.tail.Write(p)
	compactTail(&w.tail, 2*maxStatsTail, maxStatsTail)
}

// bodyHash is a hexadecimal prefix of the media response hash, "" when no media
// body was written.
func (w *activityWriter) bodyHash() string {
	if w.hash == nil {
		return ""
	}
	return hex.EncodeToString(w.hash.Sum(nil))[:16]
}

// isMediaResponse reports whether a response body is binary media the router
// never captures in memory: audio, video, or an opaque octet stream.
func isMediaResponse(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	return strings.HasPrefix(ct, "audio/") ||
		strings.HasPrefix(ct, "video/") ||
		ct == "application/octet-stream"
}

func (w *activityWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *activityWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Hijack records the 101 and keeps the session's wsConn (sessionWriter wraps
// every proxied websocket) so the row can count frames each way.
func (w *activityWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, brw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	w.ws, _ = conn.(*wsConn)
	w.status, w.wroteHead = http.StatusSwitchingProtocols, true
	return conn, brw, nil
}

func (r *Router) wrapProxy(w http.ResponseWriter, req *http.Request, model, target string) (http.ResponseWriter, func()) {
	if r.activity == nil {
		return w, func() {}
	}
	started := time.Now()
	isGen := isGenerationRequest(req.Method, req.URL.Path)
	isImg := isImageRequest(req.URL.Path)
	isAdmin := isVoiceAdmin(req.Method, req.URL.Path)
	// A logged request keeps its audio up to the capture cap for the player.
	rec := &activityWriter{
		ResponseWriter: w,
		max:            maxClipSource,
		started:        started,
		keepMedia:      isGen,
		isGen:          isGen,
		isImg:          isImg,
		isAdmin:        isAdmin,
	}
	if isImg {
		rec.max = maxImageBody
	}
	rec.noCap = r.noCapture(req)
	rec.trace = r.startSpan(req, isGen || isWebsocketUpgrade(req))
	// Tee the request body as the proxy streams it, instead of reading it all
	// into memory first, so a large upload is not buffered a second time. An
	// image pipeline that rewrites the body already kept the client's original
	// bytes, so the capture keeps those instead.
	original, isOriginal := req.Context().Value(originalImageBodyKey{}).(*originalImageBody)
	// Same rule as recordProxy's logged, known before the upgrade is answered.
	if isWebsocketUpgrade(req) || isGen || isAdmin {
		e := InProgressEntry{
			Model: model, Target: target, Method: req.Method, Path: req.URL.Path,
			Started: started, FromPeer: r.fromPeer(req),
		}
		if isOriginal && !rec.noCap {
			e.Prompt = promptPreview(original.body)
		}
		rec.log, rec.live = r.activity, r.activity.begin(e)
	}
	var cap *captureReader
	if !isOriginal && req.Body != nil && req.Body != http.NoBody {
		cap = &captureReader{rc: req.Body, max: maxClipSource}
		if live := rec.live; live != nil && !rec.noCap {
			// The proxy reads the body as it starts sending, so the preview
			// shows within moments of the request starting.
			// shortcut: no preview for a body over maxClipSource (large vision or upload), parse a prefix if that matters.
			cap.onEOF = func(b []byte) {
				p := promptPreview(b)
				r.activity.update(live, func(e *InProgressEntry) { e.Prompt = p })
			}
		}
		req.Body = cap
	}
	return rec, func() {
		if rec.live != nil {
			// Whatever the outcome, panics and client disconnects included.
			defer r.activity.end(rec.live.ID)
		}
		if isOriginal {
			// A backend that answers before reading the upload leaves the rest
			// unread, the same as the captureReader path below.
			trunc := original.truncated || (!original.eof.Load() && original.hasBody)
			r.recordProxy(req, rec, started, original.body, original.bytes.Load(), trunc, model, target)
			return
		}
		var reqBody []byte
		var reqBytes int64
		var reqTrunc bool
		if cap != nil {
			// A backend that answers before reading the upload leaves the body
			// undrained: flag the capture as partial rather than complete.
			reqBody, reqBytes, reqTrunc = cap.buf.Bytes(), cap.n, cap.truncated || (!cap.eof && req.ContentLength != 0)
		}
		r.recordProxy(req, rec, started, reqBody, reqBytes, reqTrunc, model, target)
	}
}

func (r *Router) recordProxy(req *http.Request, rec *activityWriter, started time.Time, reqBody []byte, reqBytes int64, reqTrunc bool, model, target string) {
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	ct := rec.Header().Get("Content-Type")
	if ct == "" {
		ct = rec.sniffed
	}
	var tokens TokenStats
	if !rec.media && !rec.isImg {
		tokens = parseTokenStats(rec.body.Bytes(), ct)
		// A clipped stream carries its usage/timings in the tail, after the
		// capture limit. Later chunks win, as they do within one body.
		if rec.truncated && rec.tail.Len() > 0 {
			tokens = mergeTokenStats(tokens, parseTokenStats(rec.tail.Bytes(), ct))
		}
	}
	ttft := rec.ttftMs
	if !rec.ttftSet {
		ttft = roundMs(tokens.PromptMs)
	}
	entry := ActivityEntry{
		Timestamp:   started,
		Model:       model,
		Target:      target,
		Method:      req.Method,
		Path:        req.URL.Path,
		Status:      status,
		ContentType: ct,
		DurationMs:  int(time.Since(started).Milliseconds()),
		TTFTMs:      ttft,
		Tokens:      tokens,
		FromPeer:    r.fromPeer(req),
	}
	if rec.live != nil {
		entry.ID = rec.live.ID
	}
	// A realtime session is logged once, when its websocket closes.
	logged := rec.ws != nil || rec.isGen || rec.isAdmin
	if logged {
		entry.Media = mediaStats(req, rec, reqBody, reqBytes, entry.DurationMs)
		if status < 300 && pathAPIType(req.URL.Path) == config.APITypeDecision {
			entry.Decision = decisionStats(reqBody, rec.body.Bytes())
		}
	}
	// Metrics see every proxied request, even when the activity ring is
	// disabled or filters the row out.
	if r.metrics != nil {
		r.metrics.Observe(entry)
	}
	r.traceProxy(req, rec, entry, reqBody)
	if r.activity == nil || !logged {
		return
	}
	entry.RespBytes = rec.respBytes
	entry.BodyHash = rec.bodyHash()
	if rec.noCap {
		// Keep timing and token counts only: no body, transcript or answer.
		entry.NoCapture, entry.Decision = true, nil
		if entry.Media != nil {
			entry.Media.Text, entry.Media.Playable = "", false
		}
		r.activity.record(entry, ActivityCapture{}, nil, "", [2][]preview{})
		return
	}
	reqStr, fields, reqStrs, clipped := clipCaptureWithStrings(reqBody, "request.")
	// Previews are kept only for a side whose images clipping replaced with
	// placeholders; images still inline in the capture need none.
	reqClipped := len(fields) > 0
	var respStr string
	var respStrs []jsonString
	var respCut, respClipped bool
	var blob []byte
	blobType := "image/jpeg"
	if rec.media {
		// Kept media bytes are served whole as the row's audio, never as text,
		// and only when the response fitted the cap.
		if !rec.truncated && rec.body.Len() > 0 {
			blob, blobType = rec.body.Bytes(), ct
			if entry.Media != nil {
				entry.Media.Playable = true
			}
		}
	} else {
		var respFields []string
		respStr, respFields, respStrs, respCut = clipCaptureWithStrings(rec.body.Bytes(), "response.")
		respClipped = len(respFields) > 0
		fields = append(fields, respFields...)
		if rec.isImg {
			if rec.truncated {
				entry.ThumbIssue = fmt.Sprintf("response exceeds the %d MB image buffer", maxImageBody>>20)
			} else {
				thumb, issue := thumbFromImageResponse(rec.body.Bytes())
				entry.ThumbIssue = issue
				blob = thumb
			}
		}
	}
	var previews [2][]preview
	// Only a body that can hold an image is walked: every image path, and a
	// chat request with an image_url data URL.
	if reqClipped && (rec.isImg || bytes.Contains(reqBody, []byte(`"data:image/`))) {
		previews[0] = imagePreviewsFromStrings(reqStrs)
	}
	if respClipped && rec.isImg && !rec.media && !rec.truncated {
		previews[1] = imagePreviewsFromStrings(respStrs)
	}
	r.activity.record(entry, ActivityCapture{
		ReqHeaders:    copyHeaderMap(req.Header),
		ReqBody:       reqStr,
		RespHeaders:   copyHeaderMap(rec.Header()),
		RespBody:      respStr,
		Truncated:     reqTrunc || clipped || respCut || (rec.truncated && !rec.media),
		ClippedFields: fields,
		Notes:         imageNotesFrom(req),
	}, blob, blobType, previews)
}

// captureReader passes the request body through to the backend while keeping
// the first bytes for the activity capture: up to max of a JSON body, up to
// maxCaptureBody of anything else.
type captureReader struct {
	rc        io.ReadCloser
	buf       bytes.Buffer
	max       int
	truncated bool
	eof       bool  // the body was read to its end
	n         int64 // bytes read in total, captured or not
	// onEOF, when set, gets the whole body once it is read and not clipped.
	onEOF func([]byte)
}

func (c *captureReader) Read(p []byte) (int, error) {
	n, err := c.rc.Read(p)
	c.n += int64(n)
	if n > 0 {
		head := c.buf.Bytes()
		if len(head) == 0 {
			head = p[:n]
		}
		if writeBounded(&c.buf, p[:n], captureLimit(head, c.max)) != nil {
			c.truncated = true
		}
	}
	if err == io.EOF {
		if !c.eof && !c.truncated && c.onEOF != nil {
			c.onEOF(c.buf.Bytes())
		}
		c.eof = true
	} else if err != nil {
		// The client went away or the body hit the cap: the capture is partial.
		c.truncated = true
	}
	return n, err
}

func (c *captureReader) Close() error { return c.rc.Close() }
