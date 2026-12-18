package tracing

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

// Span kinds and status codes, as numbered in the OTLP protocol.
const (
	KindServer = 2
	KindClient = 3

	StatusUnset = 0
	StatusOK    = 1
	StatusError = 2
)

// Span is one finished span, ready to encode.
type Span struct {
	TraceID      TraceID
	SpanID       SpanID
	ParentSpanID SpanID // zero for a root span
	Name         string
	Kind         int
	Start, End   time.Time
	Attrs        []Attr
	StatusCode   int
	StatusMsg    string
}

// Attr is one span or resource attribute. Exactly one value field is used,
// picked by the constructor.
type Attr struct {
	Key  string
	kind byte // 's' string, 'i' int, 'f' float, 'b' bool
	s    string
	i    int64
	f    float64
	b    bool
}

// String, Int, Float and Bool build attributes.
func String(k, v string) Attr        { return Attr{Key: k, kind: 's', s: v} }
func Int(k string, v int64) Attr     { return Attr{Key: k, kind: 'i', i: v} }
func Float(k string, v float64) Attr { return Attr{Key: k, kind: 'f', f: v} }
func Bool(k string, v bool) Attr     { return Attr{Key: k, kind: 'b', b: v} }

// Value returns the attribute's value as a Go value, for tests and lookups.
func (a Attr) Value() any {
	switch a.kind {
	case 'i':
		return a.i
	case 'f':
		return a.f
	case 'b':
		return a.b
	}
	return a.s
}

// NewTraceID and NewSpanID return random W3C ids.
func NewTraceID() TraceID {
	var t TraceID
	for t.IsZero() {
		_, _ = rand.Read(t[:])
	}
	return t
}

func NewSpanID() SpanID {
	var s SpanID
	for s.IsZero() {
		_, _ = rand.Read(s[:])
	}
	return s
}

// ParseTraceparent reads a W3C traceparent header
// ("00-<32 hex trace id>-<16 hex parent id>-<2 hex flags>"). ok is false for a
// missing, malformed or all-zero value.
func ParseTraceparent(h string) (TraceID, SpanID, bool) {
	var t TraceID
	var s SpanID
	parts := strings.Split(strings.TrimSpace(h), "-")
	if len(parts) < 4 || len(parts[0]) != 2 || parts[0] == "ff" ||
		len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return t, s, false
	}
	if parts[0] == "00" && len(parts) != 4 {
		return t, s, false
	}
	if _, err := hex.Decode(t[:], []byte(parts[1])); err != nil {
		return t, s, false
	}
	if _, err := hex.Decode(s[:], []byte(parts[2])); err != nil {
		return t, s, false
	}
	if t.IsZero() || s.IsZero() {
		return t, s, false
	}
	return t, s, true
}

// Traceparent formats a sampled W3C traceparent header.
func Traceparent(t TraceID, s SpanID) string {
	return "00-" + t.String() + "-" + s.String() + "-01"
}

// OTLP/HTTP JSON wire shapes. Field names follow the protobuf JSON mapping
// (lowerCamelCase); ids are hex strings and 64-bit integers are strings.
type (
	otlpTraces struct {
		ResourceSpans []otlpResourceSpans `json:"resourceSpans"`
	}
	otlpResourceSpans struct {
		Resource   otlpResource     `json:"resource"`
		ScopeSpans []otlpScopeSpans `json:"scopeSpans"`
	}
	otlpResource struct {
		Attributes []otlpKV `json:"attributes"`
	}
	otlpScopeSpans struct {
		Scope otlpScope  `json:"scope"`
		Spans []otlpSpan `json:"spans"`
	}
	otlpScope struct {
		Name string `json:"name"`
	}
	otlpSpan struct {
		TraceID           string     `json:"traceId"`
		SpanID            string     `json:"spanId"`
		ParentSpanID      string     `json:"parentSpanId,omitempty"`
		Name              string     `json:"name"`
		Kind              int        `json:"kind"`
		StartTimeUnixNano string     `json:"startTimeUnixNano"`
		EndTimeUnixNano   string     `json:"endTimeUnixNano"`
		Attributes        []otlpKV   `json:"attributes,omitempty"`
		Status            otlpStatus `json:"status"`
	}
	otlpStatus struct {
		Code    int    `json:"code,omitempty"`
		Message string `json:"message,omitempty"`
	}
	otlpKV struct {
		Key   string    `json:"key"`
		Value otlpValue `json:"value"`
	}
	otlpValue struct {
		StringValue *string  `json:"stringValue,omitempty"`
		IntValue    *string  `json:"intValue,omitempty"`
		DoubleValue *float64 `json:"doubleValue,omitempty"`
		BoolValue   *bool    `json:"boolValue,omitempty"`
	}
)

func encodeAttrs(attrs []Attr) []otlpKV {
	out := make([]otlpKV, 0, len(attrs))
	for _, a := range attrs {
		kv := otlpKV{Key: a.Key}
		switch a.kind {
		case 'i':
			s := strconv.FormatInt(a.i, 10)
			kv.Value.IntValue = &s
		case 'f':
			f := a.f
			if math.IsNaN(f) || math.IsInf(f, 0) {
				continue // not representable in JSON
			}
			kv.Value.DoubleValue = &f
		case 'b':
			b := a.b
			kv.Value.BoolValue = &b
		default:
			s := a.s
			kv.Value.StringValue = &s
		}
		out = append(out, kv)
	}
	return out
}

func unixNano(t time.Time) string { return strconv.FormatInt(t.UnixNano(), 10) }

// encodeTraces builds one OTLP ExportTraceServiceRequest body.
func encodeTraces(resource []Attr, scope string, spans []Span) []byte {
	out := make([]otlpSpan, 0, len(spans))
	for _, s := range spans {
		os := otlpSpan{
			TraceID:           s.TraceID.String(),
			SpanID:            s.SpanID.String(),
			Name:              s.Name,
			Kind:              s.Kind,
			StartTimeUnixNano: unixNano(s.Start),
			EndTimeUnixNano:   unixNano(s.End),
			Attributes:        encodeAttrs(s.Attrs),
			Status:            otlpStatus{Code: s.StatusCode, Message: s.StatusMsg},
		}
		if !s.ParentSpanID.IsZero() {
			os.ParentSpanID = s.ParentSpanID.String()
		}
		out = append(out, os)
	}
	body, _ := json.Marshal(otlpTraces{ResourceSpans: []otlpResourceSpans{{
		Resource:   otlpResource{Attributes: encodeAttrs(resource)},
		ScopeSpans: []otlpScopeSpans{{Scope: otlpScope{Name: scope}, Spans: out}},
	}}})
	return body
}
