package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parseOneStanza(t *testing.T, extra string) (*Stanza, error) {
	t.Helper()
	cfg, err := Parse([]byte("start_port: 5900\nstanzas:\n  - model_id: m\n    command: \"x --port {port}\"\n    vram_mb: 0\n" + extra))
	if err != nil {
		return nil, err
	}
	return cfg.Stanza("m"), nil
}

func TestSamplingDefaultsParse(t *testing.T) {
	s, err := parseOneStanza(t, "    sampling_defaults: {temperature: 0.6, top_p: 0.95, top_k: 20, min_p: 0}\n")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{"temperature": 0.6, "top_p": 0.95, "top_k": 20, "min_p": 0}
	if len(s.SamplingDefaults) != len(want) {
		t.Fatalf("sampling_defaults = %v, want %v", s.SamplingDefaults, want)
	}
	for k, v := range want {
		if got, ok := s.SamplingDefaults[k]; !ok || got != v {
			t.Errorf("%s = %v (set %v), want %v", k, got, ok, v)
		}
	}
}

func TestSamplingDefaultsOffWhenAbsent(t *testing.T) {
	s, err := parseOneStanza(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.SamplingDefaults) != 0 {
		t.Fatalf("sampling_defaults = %v, want none", s.SamplingDefaults)
	}
}

func TestSamplingDefaultsRejectUnknownKey(t *testing.T) {
	_, err := parseOneStanza(t, "    sampling_defaults: {temprature: 0.6}\n")
	if err == nil || !strings.Contains(err.Error(), "temprature") {
		t.Fatalf("err = %v, want it to name the unknown key", err)
	}
}

func TestGenerationConfigSeedsMissingDefaults(t *testing.T) {
	dir := t.TempDir()
	gc := filepath.Join(dir, "generation_config.json")
	if err := os.WriteFile(gc, []byte(`{"do_sample": true, "temperature": 1.0, "top_p": 0.95, "top_k": 64, "bos_token_id": 2, "repetition_penalty": 1.05}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := parseOneStanza(t, "    generation_config: "+gc+"\n    sampling_defaults: {temperature: 0.6}\n")
	if err != nil {
		t.Fatal(err)
	}
	if s.SamplingDefaults["temperature"] != 0.6 {
		t.Errorf("temperature = %v, want the stanza's 0.6 to win", s.SamplingDefaults["temperature"])
	}
	if s.SamplingDefaults["top_p"] != 0.95 || s.SamplingDefaults["top_k"] != 64 || s.SamplingDefaults["repetition_penalty"] != 1.05 {
		t.Errorf("seeded defaults = %v", s.SamplingDefaults)
	}
	if _, ok := s.SamplingDefaults["bos_token_id"]; ok {
		t.Errorf("non-sampling key imported: %v", s.SamplingDefaults)
	}
}

func TestGenerationConfigGreedyImportsNothing(t *testing.T) {
	gc := filepath.Join(t.TempDir(), "generation_config.json")
	if err := os.WriteFile(gc, []byte(`{"do_sample": false, "temperature": 0.7}`), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := parseOneStanza(t, "    generation_config: "+gc+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.SamplingDefaults) != 0 {
		t.Fatalf("do_sample false imported %v", s.SamplingDefaults)
	}
}

func TestGenerationConfigMissingFileFails(t *testing.T) {
	_, err := parseOneStanza(t, "    generation_config: /nonexistent/generation_config.json\n")
	if err == nil || !strings.Contains(err.Error(), "generation_config") {
		t.Fatalf("err = %v, want a generation_config error", err)
	}
}

func TestModelMetaFieldsValidate(t *testing.T) {
	s, err := parseOneStanza(t, "    context_length: 131072\n    max_completion_tokens: 32768\n    thinking_levels: [low, medium, high, xhigh]\n    supported_parameters: [temperature, tools]\n")
	if err != nil {
		t.Fatal(err)
	}
	if s.ContextLength != 131072 || s.MaxCompletionTokens != 32768 || len(s.ThinkingLevels) != 4 || len(s.SupportedParameters) != 2 {
		t.Fatalf("parsed %+v", s)
	}
	for _, bad := range []string{
		"    context_length: -1\n",
		"    max_completion_tokens: -5\n",
		"    thinking_levels: [extreme]\n",
	} {
		if _, err := parseOneStanza(t, bad); err == nil {
			t.Errorf("%q parsed, want an error", strings.TrimSpace(bad))
		}
	}
}

func TestStanzaVariants(t *testing.T) {
	base := "start_port: 5900\nstanzas:\n  - model_id: m\n    command: \"x -m q8 --port {port}\"\n    vram_mb: 30000\n    device: \"1\"\n"
	cfg, err := Parse([]byte(base + "    env: [\"A=1\"]\n    variants:\n      - {name: small, command: \"x -m q4 --port {port}\", vram_mb: 12000, context_length: 32768}\n      - {command: \"x -m q3 --port {port}\", vram_mb: 9000, env: [\"B=2\"]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Stanza("m")
	if s.VariantCount() != 2 {
		t.Fatalf("variants = %d", s.VariantCount())
	}
	v := s.Variant(1)
	if v.ModelID != "m" || v.VramMB != 12000 || v.ContextLength != 32768 || v.Port != s.Port ||
		!strings.Contains(v.Command, fmt.Sprintf("--port %d", s.Port)) || v.Env[0] != "A=1" || v.VariantName != "small" {
		t.Fatalf("variant 1 = %+v", v)
	}
	if w := s.Variant(2); w.VariantName != "variant-2" || w.Env[0] != "B=2" {
		t.Fatalf("variant 2 name %q env %v", w.VariantName, w.Env)
	}
	if s.Variant(0) != s || s.Variant(9) != nil {
		t.Fatal("Variant(0) must be the stanza and an out-of-range index nil")
	}
	for extra, want := range map[string]string{
		"    variants:\n      - {command: \"x --port {port}\", vram_mb: 30000}\n":                   "smaller",
		"    variants:\n      - {vram_mb: 1000}\n":                                                  "command",
		"    max_instances: 2\n    variants:\n      - {command: \"x --port {port}\", vram_mb: 1}\n": "max_instances",
		"    variants:\n      - {command: \"x --port {port}\", vram_mb: 1, context_length: -1}\n":   "context_length",
	} {
		if _, err := Parse([]byte(base + extra)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", extra, err, want)
		}
	}
}

func TestPeerAPIKeyEnv(t *testing.T) {
	base := "start_port: 5900\npeers:\n  - name: far\n    kind: openai\n    base_url: http://127.0.0.1:9\n    models: [x]\n"
	t.Setenv("MR_TEST_SET_KEY", "fictional")
	cfg, err := Parse([]byte(base + "    api_key_env: MR_TEST_SET_KEY\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Peer("far").APIKeyEnv != "MR_TEST_SET_KEY" {
		t.Fatalf("api_key_env = %q", cfg.Peer("far").APIKeyEnv)
	}
	_, err = Parse([]byte(base + "    api_key_env: MR_TEST_UNSET_KEY_243\n"))
	if err == nil || !strings.Contains(err.Error(), "MR_TEST_UNSET_KEY_243") {
		t.Fatalf("unset variable: err = %v, want it named", err)
	}
	if _, err := Parse([]byte(base + "    api_key_env: \"not a name\"\n")); err == nil {
		t.Fatal("invalid variable name accepted")
	}
}

func TestPeerDiscoverModelsValidates(t *testing.T) {
	base := "start_port: 5900\npeers:\n  - name: far\n    base_url: http://127.0.0.1:9\n"
	cases := map[string]string{
		"    kind: router\n    discover_models: true\n    include: [\"*\"]\n": "kind openai",
		"    kind: openai\n    discover_models: true\n":                       "include",
		"    kind: openai\n    include: [\"\"]\n":                             "bad pattern",
	}
	for extra, want := range cases {
		_, err := Parse([]byte(base + extra))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", extra, err, want)
		}
	}
	if _, err := Parse([]byte(base + "    kind: openai\n    discover_models: true\n    include: [\"vendor/*\"]\n    exclude: [\"*-preview\"]\n")); err != nil {
		t.Fatalf("valid discovery config: %v", err)
	}
}

func TestGlobMatch(t *testing.T) {
	for _, c := range []struct {
		g, id string
		want  bool
	}{
		{"*", "vendor/model", true},
		{"vendor/*", "vendor/a/b", true},
		{"*-preview", "vendor/alpha-preview", true},
		{"*-preview", "vendor/alpha", false},
		{"vendor/a?pha", "vendor/alpha", true},
		{"a.b", "axb", false},
		{"other/*", "vendor/x", false},
	} {
		if got := GlobMatch(c.g, c.id); got != c.want {
			t.Errorf("GlobMatch(%q, %q) = %v, want %v", c.g, c.id, got, c.want)
		}
	}
}

func TestActivityConfig(t *testing.T) {
	cfg, err := Parse([]byte("activity:\n  store: {path: /tmp/x.jsonl}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if s := cfg.Activity.Store; s.MaxMB != 500 || s.MaxAgeDays != 14 {
		t.Fatalf("defaults = %+v, want 500 MB and 14 days", s)
	}
	t.Setenv("MR_TEST_NOCAP", "fictional")
	cfg, err = Parse([]byte("activity:\n  no_capture: {key_envs: [MR_TEST_NOCAP], sources: [10.99.0.0/16, 203.0.113.5]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if nc := cfg.Activity.NoCapture; len(nc.Keys) != 1 || nc.Keys[0] != "fictional" || len(nc.SourcePrefixes) != 2 {
		t.Fatalf("no_capture = %+v", nc)
	}
	for raw, want := range map[string]string{
		"activity:\n  store: {max_mb: 10}\n":                         "path",
		"activity:\n  store: {path: /x, max_mb: -1}\n":               "negative",
		"activity:\n  no_capture: {key_envs: [MR_TEST_UNSET_247]}\n": "MR_TEST_UNSET_247",
		"activity:\n  no_capture: {key_envs: [\"bad name\"]}\n":      "valid",
		"activity:\n  no_capture: {sources: [nope]}\n":               "sources",
		"activity:\n  no_capture: {peers: [\"\"]}\n":                 "peers",
	} {
		if _, err := Parse([]byte(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", raw, err, want)
		}
	}
}
