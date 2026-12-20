package router

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"model-router/internal/config"
	"model-router/internal/tracing"
)

// Headers the trace export reads or sets.
const (
	headerTraceparent = "Traceparent"
	// headerTraced tells a peer router that the node the client hit exports
	// this request's span, so the peer does not export a duplicate.
	headerTraced = "X-Model-Router-Traced"
	// headerSessionID is the generic session header. It is forwarded to the
	// backend; the X-Langfuse-* headers are router-only and stripped.
	headerSessionID         = "X-Session-Id"
	headerLangfuseSessionID = "X-Langfuse-Session-Id"
	headerLangfuseUserID    = "X-Langfuse-User-Id"
	headerLangfuseTraceName = "X-Langfuse-Trace-Name"
	langfuseHeaderPrefix    = "X-Langfuse-"
	// maxTraceAttr caps a header-derived attribute (session, user, name).
	maxTraceAttr = 200
)

// spanCtx is one proxied request's trace position, fixed when the request
// starts so the outgoing traceparent and the exported span agree.
type spanCtx struct {
	trace  tracing.TraceID
	span   tracing.SpanID
	parent tracing.SpanID // zero when this span is the trace root
	// Read from the client headers before forwarding.
	session, user, traceName string
}

// StartTracing starts the OTLP trace exporter for o. Call it once, before
// the server takes requests. A disabled block is a no-op.
func (r *Router) StartTracing(o config.OTel) {
	if !o.On {
		return
	}
	res := []tracing.Attr{
		tracing.String("service.name", o.ServiceName),
		tracing.String("service.instance.id", r.node),
		tracing.String("host.name", r.node),
		tracing.String("model_router.node", r.node),
	}
	r.tracer = tracing.New(tracing.Options{
		Endpoint:      o.TracesURL,
		Headers:       o.ExportHeaders,
		Resource:      res,
		ScopeName:     "model-router",
		QueueSize:     o.QueueSize,
		BatchSize:     o.BatchSize,
		FlushInterval: o.FlushInterval,
		ExportTimeout: o.ExportTimeout,
	}, r.logger)
	r.traceContent = o.CaptureContent
	r.logger.Infof("otel: exporting traces to %s (content capture %v)", redactURL(o.TracesURL), o.CaptureContent)
}

// StopTracing flushes queued spans, waiting at most until ctx ends.
func (r *Router) StopTracing(ctx context.Context) {
	if r.tracer == nil {
		return
	}
	if err := r.tracer.Shutdown(ctx); err != nil {
		r.logger.Warnf("otel: shutdown flush cut short: %v", err)
	}
}

// Tracer is the running trace exporter, nil when tracing is off.
func (r *Router) Tracer() *tracing.Exporter { return r.tracer }

// redactURL keeps only scheme, host and path: a query or userinfo may carry
// a key.
func redactURL(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return "(invalid url)"
	}
	return u.Scheme + "://" + u.Host + u.Path
}

// startSpan fixes the trace position for one proxied request and points the
// outgoing traceparent at it, so a backend or peer that traces becomes its
// child. It returns nil when the request is not exported: tracing is off, it
// is not a generation or realtime request, or the peer that sent it exports
// it already.
func (r *Router) startSpan(req *http.Request, traced bool) *spanCtx {
	if r.tracer == nil || !traced {
		return nil
	}
	if r.fromPeer(req) != "" && req.Header.Get(headerTraced) != "" {
		return nil
	}
	sc := &spanCtx{span: tracing.NewSpanID()}
	if t, p, ok := tracing.ParseTraceparent(req.Header.Get(headerTraceparent)); ok {
		sc.trace, sc.parent = t, p
	} else {
		sc.trace = tracing.NewTraceID()
	}
	sc.session = clipAttr(firstHeader(req.Header, headerLangfuseSessionID, headerSessionID))
	sc.user = clipAttr(req.Header.Get(headerLangfuseUserID))
	sc.traceName = clipAttr(req.Header.Get(headerLangfuseTraceName))
	req.Header.Set(headerTraceparent, tracing.Traceparent(sc.trace, sc.span))
	return sc
}

func firstHeader(h http.Header, names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(h.Get(n)); v != "" {
			return v
		}
	}
	return ""
}

func clipAttr(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxTraceAttr {
		s = s[:maxTraceAttr]
	}
	return s
}

// scrubTraceHeaders runs on the outgoing request clone. The X-Langfuse-*
// headers are for routers only: a backend never sees them, while a peer
// router keeps them so it can group the span if it is the one exporting. The
// traced marker goes only on a forward to a peer, and only when this node
// exports.
//
// target is the proxy target label: a peer name for a peer forward. Only a
// router-kind peer counts; an openai-kind upstream (OpenRouter) is a backend.
func (r *Router) scrubTraceHeaders(out *http.Request, target string) {
	toPeer := false
	if out.Header.Get("X-Model-Router-Peer") == r.node {
		if p := r.peerByName(target); p != nil && p.Kind != "openai" {
			toPeer = true
		}
	}
	out.Header.Del(headerTraced)
	if toPeer {
		if r.tracer != nil {
			out.Header.Set(headerTraced, "1")
		}
		return
	}
	for h := range out.Header {
		if strings.HasPrefix(h, langfuseHeaderPrefix) {
			out.Header.Del(h)
		}
	}
}

// traceProxy queues the span for one finished proxied request. Everything
// costly (body parsing, clipping, encoding) runs on the exporter goroutine;
// here it only copies values and sends on a channel.
func (r *Router) traceProxy(req *http.Request, rec *activityWriter, entry ActivityEntry, reqBody []byte) {
	sc := rec.trace
	if sc == nil || r.tracer == nil {
		return
	}
	end := time.Now()
	clientGone := req.Context().Err() != nil
	streaming := streamingBody(entry.ContentType, headBytes(rec.body.Bytes(), 512))
	var respModel string
	if !rec.media {
		respModel = responseModel(rec.body.Bytes())
	}
	var respBody []byte
	// A no-capture request exports no body and nothing read from one.
	content := r.traceContent && !rec.noCap
	if rec.noCap {
		reqBody = nil
	}
	held := int64(len(reqBody))
	if content && !rec.media {
		respBody = rec.body.Bytes()
		held += int64(len(respBody))
	}
	upgrade := rec.ws != nil
	r.tracer.Enqueue(tracing.Item{
		Bytes: held,
		Build: func() (tracing.Span, bool) {
			return buildSpan(sc, entry, end, reqBody, respBody, respModel, streaming, clientGone, upgrade, content), true
		},
	})
}

func headBytes(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

// respModelRe finds the first "model" string in a response. Backends put it
// near the top of a JSON reply and in every SSE chunk.
var respModelRe = regexp.MustCompile(`"model"\s*:\s*"([^"\\]{1,200})"`)

func responseModel(body []byte) string {
	if m := respModelRe.FindSubmatch(headBytes(body, 4096)); m != nil {
		return string(m[1])
	}
	if len(body) > 4096 {
		if m := respModelRe.FindSubmatch(body[len(body)-4096:]); m != nil {
			return string(m[1])
		}
	}
	return ""
}

// operationFor maps a proxied path to the GenAI operation name and the
// Langfuse observation type.
func operationFor(path string) (op, obsType string) {
	switch {
	case strings.HasSuffix(path, "/chat/completions"), strings.HasSuffix(path, "/messages"),
		strings.HasSuffix(path, "/responses"):
		return "chat", "generation"
	case strings.HasSuffix(path, "/completions"), strings.HasSuffix(path, "/completion"),
		strings.HasSuffix(path, "/infill"):
		return "text_completion", "generation"
	case strings.HasSuffix(path, "/embeddings"), strings.HasSuffix(path, "/embedding"):
		return "embeddings", "embedding"
	case strings.HasSuffix(path, "/rerank"), strings.HasSuffix(path, "/reranking"):
		return "rerank", "span"
	case strings.HasSuffix(path, "/systemone"):
		return "decision", "generation"
	case isImageRequest(path):
		return "image_generation", "generation"
	case strings.Contains(path, "/audio/speech"), strings.HasSuffix(path, "/audio/generations"):
		return "audio_generation", "generation"
	case strings.Contains(path, "/audio/transcriptions"), strings.Contains(path, "/audio/translations"):
		return "transcription", "generation"
	case strings.Contains(path, "/videos"):
		return "video_generation", "generation"
	case strings.HasPrefix(path, "/v1/realtime"):
		return "realtime", "generation"
	}
	return "proxy", "span"
}

// requestMeta is what the span reads from a JSON request body.
type requestMeta struct {
	Model    string         `json:"model"`
	User     string         `json:"user"`
	Stream   *bool          `json:"stream"`
	Metadata map[string]any `json:"metadata"`
}

func parseRequestMeta(body []byte) requestMeta {
	var m requestMeta
	if len(body) == 0 || body[0] != '{' && !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		return m
	}
	_ = json.Unmarshal(body, &m)
	return m
}

func metaString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return clipAttr(s)
		}
	}
	return ""
}

func buildSpan(sc *spanCtx, e ActivityEntry, end time.Time, reqBody, respBody []byte, respModel string, streaming, clientGone, upgrade, content bool) tracing.Span {
	op, obsType := operationFor(e.Path)
	meta := parseRequestMeta(reqBody)
	reqModel := cmpOr(meta.Model, e.Model)

	session := cmpOr(sc.session, metaString(meta.Metadata, "session_id", "sessionId", "langfuse_session_id"))
	user := cmpOr(sc.user, metaString(meta.Metadata, "user_id", "userId", "langfuse_user_id"), clipAttr(meta.User))
	name := cmpOr(sc.traceName, metaString(meta.Metadata, "trace_name", "langfuse_trace_name"))

	a := []tracing.Attr{
		tracing.String("gen_ai.operation.name", op),
		tracing.String("gen_ai.provider.name", "model-router"),
		tracing.String("gen_ai.system", "model-router"),
		tracing.String("gen_ai.request.model", reqModel),
		tracing.String("langfuse.observation.type", obsType),
		tracing.String("http.request.method", e.Method),
		tracing.String("url.path", e.Path),
		tracing.Int("http.response.status_code", int64(e.Status)),
		tracing.String("model_router.model", e.Model),
		tracing.String("model_router.target", e.Target),
		tracing.Int("model_router.duration_ms", int64(e.DurationMs)),
		tracing.Bool("model_router.streaming", streaming),
	}
	if respModel != "" {
		a = append(a, tracing.String("gen_ai.response.model", respModel))
	}
	if e.FromPeer != "" {
		a = append(a, tracing.String("model_router.from_peer", e.FromPeer))
	}
	if t := e.Tokens; t.PromptTokens > 0 || t.CompletionTokens > 0 {
		a = append(a,
			tracing.Int("gen_ai.usage.input_tokens", int64(t.PromptTokens)),
			tracing.Int("gen_ai.usage.output_tokens", int64(t.CompletionTokens)))
		if t.CachedTokens > 0 {
			a = append(a, tracing.Int("gen_ai.usage.cache_read.input_tokens", int64(t.CachedTokens)))
		}
		if t.TokensPerSecond > 0 {
			a = append(a, tracing.Float("model_router.tokens_per_second", t.TokensPerSecond))
		}
	}
	if e.TTFTMs > 0 {
		first := e.Timestamp.Add(time.Duration(e.TTFTMs) * time.Millisecond)
		a = append(a,
			tracing.Int("model_router.ttft_ms", int64(e.TTFTMs)),
			tracing.Float("gen_ai.server.time_to_first_token", float64(e.TTFTMs)/1000),
			tracing.String("langfuse.observation.completion_start_time", first.UTC().Format(time.RFC3339Nano)))
	}
	if session != "" {
		a = append(a,
			tracing.String("session.id", session),
			tracing.String("langfuse.session.id", session),
			tracing.String("gen_ai.conversation.id", session))
	}
	if user != "" {
		a = append(a, tracing.String("user.id", user), tracing.String("langfuse.user.id", user))
	}
	if name != "" {
		a = append(a, tracing.String("langfuse.trace.name", name))
	}
	if content {
		if in, _, _ := clipCapture(reqBody, "request."); in != "" {
			a = append(a, tracing.String("langfuse.observation.input", in))
		}
		if out := traceOutput(respBody, streaming); out != "" {
			a = append(a, tracing.String("langfuse.observation.output", out))
		}
	}

	status, msg := tracing.StatusOK, ""
	switch {
	case clientGone && !upgrade:
		status, msg = tracing.StatusError, "client disconnected"
	case e.Status >= 400:
		status, msg = tracing.StatusError, http.StatusText(e.Status)
		if e.Status == http.StatusBadGateway || e.Status == http.StatusGatewayTimeout {
			a = append(a, tracing.String("error.type", "upstream"))
		} else {
			a = append(a, tracing.String("error.type", http.StatusText(e.Status)))
		}
	}
	if status == tracing.StatusError {
		a = append(a, tracing.String("langfuse.observation.level", "ERROR"))
		if msg == "client disconnected" {
			a = append(a, tracing.String("error.type", "client_disconnect"))
		}
	}

	spanName := op + " " + reqModel
	return tracing.Span{
		TraceID:      sc.trace,
		SpanID:       sc.span,
		ParentSpanID: sc.parent,
		Name:         spanName,
		Kind:         tracing.KindServer,
		Start:        e.Timestamp,
		End:          end,
		Attrs:        a,
		StatusCode:   status,
		StatusMsg:    msg,
	}
}

// traceOutput is the exported completion: for a streamed chat reply, the
// joined text deltas; otherwise the clipped body.
func traceOutput(body []byte, streaming bool) string {
	if len(body) == 0 {
		return ""
	}
	if streaming {
		if s := joinSSEText(body); s != "" {
			return clipRunes(s, maxCaptureBody)
		}
	}
	out, _, _ := clipCapture(body, "response.")
	return out
}

// joinSSEText concatenates choices[].delta.content (chat) and choices[].text
// (completions) across an SSE body.
func joinSSEText(body []byte) string {
	var sb strings.Builder
	for _, line := range bytes.Split(body, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		var ev struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				Text string `json:"text"`
			} `json:"choices"`
		}
		if json.Unmarshal(bytes.TrimSpace(line[5:]), &ev) != nil {
			continue
		}
		for _, c := range ev.Choices {
			sb.WriteString(c.Delta.Content)
			sb.WriteString(c.Text)
		}
		if sb.Len() > maxCaptureBody {
			break
		}
	}
	return sb.String()
}

func cmpOr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
