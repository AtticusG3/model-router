package config

import (
	"strings"
	"testing"
)

func clearOTelEnv(t *testing.T) {
	for _, k := range []string{EnvOTLPEndpoint, EnvOTLPTracesEndpoint, EnvOTLPHeaders, EnvOTLPTracesHeaders, EnvOTelServiceName, EnvOTelSDKDisabled} {
		t.Setenv(k, "")
	}
}

func parseOTel(t *testing.T, yml string) (*Config, error) {
	t.Helper()
	return Parse([]byte("stanzas: []\n" + yml))
}

func TestOTelOffByDefault(t *testing.T) {
	clearOTelEnv(t)
	cfg, err := parseOTel(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OTel.On {
		t.Fatal("otel on with no config and no env")
	}
}

func TestOTelFileEndpointAndHeaders(t *testing.T) {
	clearOTelEnv(t)
	t.Setenv("LF_AUTH", "Basic cGs6c2s=")
	cfg, err := parseOTel(t, `otel:
  enabled: true
  endpoint: http://langfuse:3000/api/public/otel/
  headers:
    Authorization: ${LF_AUTH}
    x-langfuse-ingestion-version: "4"
`)
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.OTel
	if !o.On || o.TracesURL != "http://langfuse:3000/api/public/otel/v1/traces" {
		t.Fatalf("on=%v url=%q", o.On, o.TracesURL)
	}
	if o.ExportHeaders["Authorization"] != "Basic cGs6c2s=" || o.ExportHeaders["x-langfuse-ingestion-version"] != "4" {
		t.Fatalf("headers not resolved")
	}
	if o.ServiceName != "model-router" || o.QueueSize != DefaultOTelQueueSize || o.BatchSize != DefaultOTelBatchSize || o.CaptureContent {
		t.Fatalf("defaults wrong: %+v", o)
	}
}

func TestOTelEnvEnablesAndFileWins(t *testing.T) {
	clearOTelEnv(t)
	t.Setenv(EnvOTLPEndpoint, "http://env-collector:4318")
	t.Setenv(EnvOTLPHeaders, "Authorization=Basic%20ZW52,x-a=1")
	t.Setenv(EnvOTelServiceName, "env-svc")
	cfg, err := parseOTel(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.OTel.On || cfg.OTel.TracesURL != "http://env-collector:4318/v1/traces" ||
		cfg.OTel.ExportHeaders["Authorization"] != "Basic ZW52" || cfg.OTel.ServiceName != "env-svc" {
		t.Fatalf("env not applied: on=%v url=%q svc=%q", cfg.OTel.On, cfg.OTel.TracesURL, cfg.OTel.ServiceName)
	}

	cfg, err = parseOTel(t, `otel:
  traces_endpoint: http://file:3000/custom
  service_name: file-svc
  headers: {x-a: "2"}
`)
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.OTel
	if o.TracesURL != "http://file:3000/custom" || o.ServiceName != "file-svc" || o.ExportHeaders["x-a"] != "2" ||
		o.ExportHeaders["Authorization"] != "Basic ZW52" {
		t.Fatalf("file should win per field, env headers merge: url=%q svc=%q", o.TracesURL, o.ServiceName)
	}

	cfg, err = parseOTel(t, "otel:\n  enabled: false\n")
	if err != nil || cfg.OTel.On {
		t.Fatalf("enabled: false must beat the env (err=%v)", err)
	}
	t.Setenv(EnvOTelSDKDisabled, "true")
	cfg, err = parseOTel(t, "")
	if err != nil || cfg.OTel.On {
		t.Fatalf("OTEL_SDK_DISABLED must switch it off (err=%v)", err)
	}
}

func TestOTelErrors(t *testing.T) {
	clearOTelEnv(t)
	cases := map[string]string{
		"no endpoint":   "otel:\n  enabled: true\n",
		"bad scheme":    "otel:\n  enabled: true\n  endpoint: ftp://x\n",
		"missing var":   "otel:\n  enabled: true\n  endpoint: http://x\n  headers: {Authorization: ${NOPE_NOT_SET_123}}\n",
		"negative size": "otel:\n  enabled: true\n  endpoint: http://x\n  queue_size: -1\n",
	}
	for name, yml := range cases {
		if _, err := parseOTel(t, yml); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	t.Setenv("SECRET_V", "sk-lf-secret")
	t.Setenv(EnvOTLPHeaders, "garbage-sk-lf-secret")
	_, err := parseOTel(t, "otel:\n  enabled: true\n  endpoint: http://x\n")
	if err == nil || strings.Contains(err.Error(), "sk-lf") {
		t.Fatalf("bad env headers must fail without echoing the value: %v", err)
	}
}
