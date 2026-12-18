package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// Standard OpenTelemetry exporter environment variables the otel: block reads.
const (
	EnvOTLPEndpoint       = "OTEL_EXPORTER_OTLP_ENDPOINT"
	EnvOTLPTracesEndpoint = "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"
	EnvOTLPHeaders        = "OTEL_EXPORTER_OTLP_HEADERS"
	EnvOTLPTracesHeaders  = "OTEL_EXPORTER_OTLP_TRACES_HEADERS"
	EnvOTelServiceName    = "OTEL_SERVICE_NAME"
	EnvOTelSDKDisabled    = "OTEL_SDK_DISABLED"

	DefaultOTelServiceName = "model-router"
	DefaultOTelQueueSize   = 2048
	DefaultOTelBatchSize   = 256
	DefaultOTelTimeout     = 10 * time.Second
	DefaultOTelFlush       = 2 * time.Second
	otlpTracesPath         = "/v1/traces"
)

// OTel is the optional OpenTelemetry trace export (OTLP/HTTP JSON). It is off
// unless enabled: true, or the key is absent and an OTLP endpoint env var is
// set. The file wins over the env for every field it sets; header maps merge,
// with the file's keys winning. It is read at startup only: a reload keeps
// the running values.
type OTel struct {
	// Enabled is nil when the key is absent.
	Enabled *bool `yaml:"enabled"`
	// Endpoint is the OTLP/HTTP base URL; /v1/traces is appended. For
	// Langfuse v4: http://<host>:3000/api/public/otel.
	Endpoint string `yaml:"endpoint"`
	// TracesEndpoint is the full traces URL, used as given. Wins over Endpoint.
	TracesEndpoint string `yaml:"traces_endpoint"`
	// Headers go on every export. A value may name an env var as ${VAR} so
	// keys stay out of the file. Never logged, shown or captured.
	Headers map[string]string `yaml:"headers" json:"-"`
	// ServiceName is the service.name resource attribute. Default model-router.
	ServiceName string `yaml:"service_name"`
	// CaptureContent exports request and response bodies (clipped like the
	// Activity capture). Off by default.
	CaptureContent bool `yaml:"capture_content"`
	// QueueSize is spans waiting to send (default 2048); BatchSize spans per
	// export (default 256). A full queue drops spans and counts them.
	QueueSize int `yaml:"queue_size"`
	BatchSize int `yaml:"batch_size"`
	// ExportTimeoutSeconds bounds one export POST (default 10).
	ExportTimeoutSeconds int `yaml:"export_timeout_seconds"`
	// FlushIntervalSeconds is the longest a queued span waits (default 2).
	FlushIntervalSeconds int `yaml:"flush_interval_seconds"`

	// Derived by parse.
	On            bool              `yaml:"-"`
	TracesURL     string            `yaml:"-"`
	ExportHeaders map[string]string `yaml:"-" json:"-"`
	ExportTimeout time.Duration     `yaml:"-"`
	FlushInterval time.Duration     `yaml:"-"`
}

// parse resolves the env fallbacks and defaults and validates the block.
func (o *OTel) parse() error {
	envTraces := strings.TrimSpace(os.Getenv(EnvOTLPTracesEndpoint))
	envBase := strings.TrimSpace(os.Getenv(EnvOTLPEndpoint))
	switch {
	case o.Enabled != nil:
		o.On = *o.Enabled
	default:
		o.On = envTraces != "" || envBase != ""
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv(EnvOTelSDKDisabled)), "true") {
		o.On = false
	}
	if !o.On {
		return nil
	}

	switch {
	case o.TracesEndpoint != "":
		o.TracesURL = o.TracesEndpoint
	case o.Endpoint != "":
		o.TracesURL = appendTracesPath(o.Endpoint)
	case envTraces != "":
		o.TracesURL = envTraces
	case envBase != "":
		o.TracesURL = appendTracesPath(envBase)
	default:
		return fmt.Errorf("otel: enabled but no endpoint (set otel.endpoint, otel.traces_endpoint or %s)", EnvOTLPEndpoint)
	}
	u, err := url.Parse(o.TracesURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		// The URL itself is not echoed: it may carry credentials.
		return fmt.Errorf("otel: endpoint must be an http or https URL")
	}

	o.ExportHeaders = map[string]string{}
	for _, env := range []string{EnvOTLPHeaders, EnvOTLPTracesHeaders} {
		h, err := parseOTLPHeaders(os.Getenv(env))
		if err != nil {
			return fmt.Errorf("otel: %s: %w", env, err)
		}
		for k, v := range h {
			o.ExportHeaders[k] = v
		}
	}
	for k, v := range o.Headers {
		k = strings.TrimSpace(k)
		if k == "" {
			return fmt.Errorf("otel.headers: empty header name")
		}
		v, err := expandHeaderValue(v)
		if err != nil {
			return fmt.Errorf("otel.headers[%s]: %w", k, err)
		}
		o.ExportHeaders[k] = v
	}

	if o.ServiceName == "" {
		o.ServiceName = strings.TrimSpace(os.Getenv(EnvOTelServiceName))
	}
	if o.ServiceName == "" {
		o.ServiceName = DefaultOTelServiceName
	}
	if o.QueueSize < 0 || o.BatchSize < 0 || o.ExportTimeoutSeconds < 0 || o.FlushIntervalSeconds < 0 {
		return fmt.Errorf("otel: queue_size, batch_size, export_timeout_seconds and flush_interval_seconds must not be negative")
	}
	if o.QueueSize == 0 {
		o.QueueSize = DefaultOTelQueueSize
	}
	if o.BatchSize == 0 {
		o.BatchSize = DefaultOTelBatchSize
	}
	o.ExportTimeout = DefaultOTelTimeout
	if o.ExportTimeoutSeconds > 0 {
		o.ExportTimeout = time.Duration(o.ExportTimeoutSeconds) * time.Second
	}
	o.FlushInterval = DefaultOTelFlush
	if o.FlushIntervalSeconds > 0 {
		o.FlushInterval = time.Duration(o.FlushIntervalSeconds) * time.Second
	}
	return nil
}

func appendTracesPath(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(base, otlpTracesPath) {
		return base
	}
	return base + otlpTracesPath
}

// parseOTLPHeaders reads the OTEL_EXPORTER_OTLP_HEADERS form: comma-separated
// key=value pairs with URL-encoded values.
func parseOTLPHeaders(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		k, v, ok := strings.Cut(pair, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			// The pair is not echoed: it may hold a key.
			return nil, fmt.Errorf("malformed header pair (want key=value)")
		}
		dv, err := url.QueryUnescape(strings.TrimSpace(v))
		if err != nil {
			dv = strings.TrimSpace(v)
		}
		out[k] = dv
	}
	return out, nil
}

// expandHeaderValue replaces ${VAR} references with the env value. A named
// variable that is unset is an error, so a missing key fails at load rather
// than sending an empty Authorization header.
func expandHeaderValue(v string) (string, error) {
	var missing string
	out := os.Expand(v, func(name string) string {
		val, ok := os.LookupEnv(name)
		if !ok && missing == "" {
			missing = name
		}
		return val
	})
	if missing != "" {
		return "", fmt.Errorf("env var %s is not set", missing)
	}
	return out, nil
}
