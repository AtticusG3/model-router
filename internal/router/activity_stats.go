package router

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"model-router/internal/config"
)

// compactTail shrinks buf to its newest low bytes once it exceeds high bytes.
func compactTail(buf *bytes.Buffer, high, low int) {
	if buf.Len() <= high {
		return
	}
	keep := append([]byte(nil), buf.Bytes()[buf.Len()-low:]...)
	buf.Reset()
	buf.Write(keep)
}

func (w *activityWriter) noteFirstToken(p []byte) {
	if w.ttftSet || len(p) == 0 || w.started.IsZero() {
		return
	}
	w.scan.Write(p)
	buf := w.scan.Bytes()
	if !streamingBody(w.Header().Get("Content-Type"), buf) || !hasGeneratedToken(buf) {
		compactTail(&w.scan, 8192, 512)
		return
	}
	w.ttftMs = roundMs(float64(time.Since(w.started).Milliseconds()))
	if w.ttftMs < 1 {
		w.ttftMs = 1
	}
	w.ttftSet = true
	w.scan.Reset()
}

// noteProgress copies the first-token time and the streamed chunk count to the
// in-progress entry once a streamed token has been seen.
// shortcut: counts SSE "data:" events (the usage and [DONE] events too), parse the deltas if a backend batches tokens per event.
func (w *activityWriter) noteProgress(p []byte) {
	if w.live == nil || !w.ttftSet {
		return
	}
	n := bytes.Count(p, []byte("data:"))
	if n == 0 && w.ttftPublished {
		return
	}
	w.ttftPublished = true
	w.log.update(w.live, func(e *InProgressEntry) {
		e.TTFTMs = w.ttftMs
		e.Tokens += n
	})
}

func streamingBody(contentType string, buf []byte) bool {
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		return true
	}
	return bytes.HasPrefix(bytes.TrimSpace(buf), []byte("data:"))
}

func hasGeneratedToken(buf []byte) bool {
	for _, key := range []string{"content", "text", "reasoning_content", "reasoning"} {
		if jsonStringFieldNonEmpty(buf, key) {
			return true
		}
	}
	return false
}

func jsonStringFieldNonEmpty(buf []byte, key string) bool {
	pat := []byte(`"` + key + `"`)
	from := 0
	for from < len(buf) {
		rel := bytes.Index(buf[from:], pat)
		if rel < 0 {
			return false
		}
		i := from + rel + len(pat)
		i = skipSpace(buf, i)
		if i >= len(buf) || buf[i] != ':' {
			from = i
			continue
		}
		i = skipSpace(buf, i+1)
		if i >= len(buf) || buf[i] != '"' {
			if i < len(buf) {
				from = i + 1
			} else {
				from = i
			}
			continue
		}
		i++
		if i >= len(buf) {
			return false
		}
		if buf[i] != '"' {
			return true
		}
		from = i + 1
	}
	return false
}

func skipSpace(buf []byte, i int) int {
	for i < len(buf) {
		switch buf[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

func roundMs(v float64) int {
	if v <= 0 {
		return 0
	}
	ms := int(math.Round(v))
	if ms < 1 {
		return 1
	}
	return ms
}

func asFloat(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		// Some job APIs send a duration as a string, e.g. "seconds":"4".
		f, _ := strconv.ParseFloat(n, 64)
		return f
	default:
		return 0
	}
}

func mergeTokenStats(dst, src TokenStats) TokenStats {
	return TokenStats{
		PromptTokens:     cmp.Or(src.PromptTokens, dst.PromptTokens),
		CachedTokens:     cmp.Or(src.CachedTokens, dst.CachedTokens),
		CompletionTokens: cmp.Or(src.CompletionTokens, dst.CompletionTokens),
		PromptPerSecond:  cmp.Or(src.PromptPerSecond, dst.PromptPerSecond),
		TokensPerSecond:  cmp.Or(src.TokensPerSecond, dst.TokensPerSecond),
		PromptMs:         cmp.Or(src.PromptMs, dst.PromptMs),
		PromptEvalTokens: cmp.Or(src.PromptEvalTokens, dst.PromptEvalTokens),
		PredictedMs:      cmp.Or(src.PredictedMs, dst.PredictedMs),
	}
}

// lenientNum decodes a JSON number or a numeric string such as "12". Any other
// value (null, bool, object, junk string) decodes to 0 without an error, so one
// mistyped counter does not drop its sibling fields.
type lenientNum float64

func (n *lenientNum) UnmarshalJSON(b []byte) error {
	var f float64
	if json.Unmarshal(b, &f) != nil {
		var s string
		if json.Unmarshal(b, &s) != nil {
			return nil
		}
		var err error
		if f, err = strconv.ParseFloat(strings.TrimSpace(s), 64); err != nil {
			return nil
		}
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	*n = lenientNum(f)
	return nil
}

// lenientObj decodes a JSON object into V and leaves V nil for any other value,
// so a mistyped "usage" or "timings" does not fail the whole payload.
type lenientObj[T any] struct{ V *T }

func (o *lenientObj[T]) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '{' {
		return nil
	}
	var v T
	if json.Unmarshal(b, &v) == nil {
		o.V = &v
	}
	return nil
}

type usagePayload struct {
	PromptTokens        lenientNum `json:"prompt_tokens"`
	CompletionTokens    lenientNum `json:"completion_tokens"`
	PromptTokensDetails lenientObj[struct {
		CachedTokens lenientNum `json:"cached_tokens"`
	}] `json:"prompt_tokens_details"`
}

type timingsPayload struct {
	PromptN            lenientNum `json:"prompt_n"`
	CacheN             lenientNum `json:"cache_n"`
	PredictedN         lenientNum `json:"predicted_n"`
	PromptPerSecond    lenientNum `json:"prompt_per_second"`
	PredictedPerSecond lenientNum `json:"predicted_per_second"`
	PromptMs           lenientNum `json:"prompt_ms"`
	PredictedMs        lenientNum `json:"predicted_ms"`
}

// tokenStatsPayload is the subset of an OpenAI / llama.cpp response payload
// that carries token counts and phase timings. Fields decode leniently, like
// the old map-based path: numeric strings count and mistyped fields read as 0.
type tokenStatsPayload struct {
	Usage   lenientObj[usagePayload]   `json:"usage"`
	Timings lenientObj[timingsPayload] `json:"timings"`
}

func (p *tokenStatsPayload) toStats() TokenStats {
	var s TokenStats
	if u := p.Usage.V; u != nil {
		s.PromptTokens = int(u.PromptTokens)
		s.CompletionTokens = int(u.CompletionTokens)
		if d := u.PromptTokensDetails.V; d != nil {
			s.CachedTokens = int(d.CachedTokens)
		}
	}
	if t := p.Timings.V; t != nil {
		if s.PromptTokens == 0 {
			// usage.prompt_tokens counts cache hits; prompt_n does not, so
			// add cache_n back to keep one meaning for PromptTokens.
			s.PromptTokens = int(t.PromptN) + int(t.CacheN)
		}
		if s.CompletionTokens == 0 {
			s.CompletionTokens = int(t.PredictedN)
		}
		s.PromptPerSecond = float64(t.PromptPerSecond)
		s.TokensPerSecond = float64(t.PredictedPerSecond)
		s.PromptMs = float64(t.PromptMs)
		s.PromptEvalTokens = int(t.PromptN)
		s.PredictedMs = float64(t.PredictedMs)
		if cached := int(t.CacheN); cached != 0 {
			s.CachedTokens = cached
		}
	}
	return s
}

func parseJSONStats(body []byte) TokenStats {
	var p tokenStatsPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return TokenStats{}
	}
	return p.toStats()
}

func parseSSEStats(body []byte) TokenStats {
	var s TokenStats
	for _, line := range bytes.Split(body, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(line[5:])
		if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
			continue
		}
		var p tokenStatsPayload
		if err := json.Unmarshal(payload, &p); err != nil {
			continue
		}
		s = mergeTokenStats(s, p.toStats())
	}
	return s
}

func parseTokenStats(body []byte, contentType string) TokenStats {
	if streamingBody(contentType, body) || bytes.Contains(body, []byte("\ndata:")) {
		if s := parseSSEStats(body); s != (TokenStats{}) {
			return s
		}
	}
	return parseJSONStats(body)
}

// mediaStats summarises an audio, video, realtime or voice library row from
// the captured bodies. It is nil for any other row, which keeps token stats.
func mediaStats(req *http.Request, rec *activityWriter, reqBody []byte, reqBytes int64, durMs int) *MediaStats {
	kind := pathAPIType(req.URL.Path)
	if rec.isAdmin {
		kind = voiceAdminKind
	}
	m := &MediaStats{Kind: kind}
	switch kind {
	case config.APITypeSpeech:
		var in struct {
			Input string `json:"input"`
			Voice string `json:"voice"`
		}
		_ = json.Unmarshal(reqBody, &in)
		m.InputChars = utf8.RuneCountInString(in.Input)
		m.Voice = in.Voice
		m.Seconds = wavSeconds(rec.body.Bytes(), rec.respBytes)
	case config.APITypeTranscription:
		m.FileName = multipartFileName(reqBody)
		m.InputBytes = reqBytes
		var resp map[string]any
		_ = json.Unmarshal(rec.body.Bytes(), &resp)
		var text string
		switch {
		case rec.status >= 400:
		case resp != nil:
			text, _ = resp["text"].(string)
			m.Language, _ = resp["language"].(string)
			m.Seconds = asFloat(resp["duration"])
		default: // response_format text, srt or vtt
			text = rec.body.String()
		}
		m.OutputChars = utf8.RuneCountInString(text)
		m.Text = clipRunes(text, 200)
	case config.APITypeVideo, config.APITypeAudioGen:
		var resp map[string]any
		_ = json.Unmarshal(rec.body.Bytes(), &resp)
		// shortcut: the row holds the submit response only, update it from the job's polls once #69 tracks jobs.
		m.JobID, _ = resp["id"].(string)
		m.State, _ = resp["status"].(string)
		if m.Seconds = asFloat(resp["seconds"]); m.Seconds == 0 {
			m.Seconds = asFloat(resp["duration"])
		}
	case config.APITypeRealtime:
		if rec.ws == nil {
			return nil
		}
		m.FramesIn, m.FramesOut, m.CloseCode = rec.ws.counts()
		m.Seconds = float64(durMs) / 1000
	case voiceAdminKind:
	default:
		return nil
	}
	return m
}

// wavSeconds is the play length of a WAV body from its header, given the first
// bytes and the full byte count; 0 when the body is not a WAV.
func wavSeconds(b []byte, total int64) float64 {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return 0
	}
	var byteRate uint32
	for i := int64(12); i+8 <= int64(len(b)); {
		size := binary.LittleEndian.Uint32(b[i+4:])
		body := i + 8
		switch string(b[i : i+4]) {
		case "fmt ":
			if body+12 <= int64(len(b)) {
				byteRate = binary.LittleEndian.Uint32(b[body+8:])
			}
		case "data":
			if byteRate == 0 {
				return 0
			}
			n, rest := int64(size), total-body
			// A streamed WAV leaves the data size at 0 or 0xFFFFFFFF.
			if size == 0 || size == math.MaxUint32 || n > rest {
				n = rest
			}
			return float64(n) / float64(byteRate)
		}
		next := body + int64(size) + int64(size&1)
		if next <= i {
			return 0
		}
		i = next
	}
	return 0
}

// multipartFileName is the first file name in a multipart body prefix, or "".
func multipartFileName(body []byte) string {
	const key = `filename="`
	i := bytes.Index(body, []byte(key))
	if i < 0 {
		return ""
	}
	rest := body[i+len(key):]
	j := bytes.IndexByte(rest, '"')
	if j < 0 || j > 255 {
		return ""
	}
	return string(rest[:j])
}

// promptPreview is the first 120 characters of a JSON request's prompt: the
// last chat message, or the prompt or input field. "" for any other body.
func promptPreview(body []byte) string {
	var b struct {
		Prompt   any `json:"prompt"`
		Input    any `json:"input"`
		Messages []struct {
			Content any `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &b) != nil {
		return ""
	}
	s := firstText(b.Prompt)
	if n := len(b.Messages); n > 0 {
		s = firstText(b.Messages[n-1].Content)
	}
	if s == "" {
		s = firstText(b.Input)
	}
	return clipRunes(s, 120)
}

// firstText is the first non-empty string in a prompt, a list of prompts or
// content parts ({"type":"text","text":...}).
func firstText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		for _, e := range t {
			if s := firstText(e); s != "" {
				return s
			}
		}
	case map[string]any:
		if s := firstText(t["text"]); s != "" {
			return s
		}
		return firstText(t["content"])
	}
	return ""
}

// clipRunes returns the first n characters of s.
func clipRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
