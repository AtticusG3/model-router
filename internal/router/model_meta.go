package router

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"model-router/internal/config"
)

// PublishedMeta is a model's deployment metadata, in the OpenRouter /v1/models
// field names. Every field is optional and omitted when unknown, never guessed.
// Peers advertise it in telemetry so a remote row carries it too.
type PublishedMeta struct {
	ContextLength       int                `json:"context_length,omitempty"`
	MaxCompletionTokens int                `json:"max_completion_tokens,omitempty"`
	InputModalities     []string           `json:"input_modalities,omitempty"`
	OutputModalities    []string           `json:"output_modalities,omitempty"`
	ThinkingLevels      []string           `json:"thinking_levels,omitempty"`
	SupportedParameters []string           `json:"supported_parameters,omitempty"`
	DefaultParameters   map[string]float64 `json:"default_parameters,omitempty"`
	HFRepo              string             `json:"hf_repo,omitempty"`
}

// backendCtx is the context a running backend reported, tied to the command
// it was started with so a changed launch is never published with an old value.
type backendCtx struct {
	n       int
	command string
}

// backendCtxProbeTimeout bounds one probe of a fresh backend.
const backendCtxProbeTimeout = 5 * time.Second

// samplingBodyMaxBytes is the largest body the sampling defaults are applied
// to. A bigger one (a long base64 upload) is sent on unchanged.
const samplingBodyMaxBytes = 32 << 20

// generationPaths are the routes that take sampling parameters.
var generationPaths = []string{
	"/v1/chat/completions", "/chat/completions", "/v1/completions", "/completions",
	"/completion", "/v1/messages", "/v1/responses",
}

// textAPITypes are the stanza types that take a context window and sampling.
func textAPIType(t string) bool {
	return t == "" || t == config.APITypeChat || t == config.APITypeDecision
}

// skipLaunchWrappers drops a CPU or priority wrapper (taskset, numactl, nice,
// env) from the front of a command, so their flags (taskset -c is a CPU list)
// are not read as the backend's.
func skipLaunchWrappers(f []string) []string {
	numactlValue := map[string]bool{"-C": true, "-N": true, "-m": true, "-c": true, "-i": true, "-p": true, "-P": true,
		"--physcpubind": true, "--cpunodebind": true, "--membind": true, "--interleave": true, "--preferred": true}
	for len(f) > 0 {
		switch path.Base(f[0]) {
		case "taskset":
			f = f[1:]
			for len(f) > 0 && strings.HasPrefix(f[0], "-") {
				f = f[1:]
			}
			if len(f) > 0 {
				f = f[1:] // the mask or CPU list
			}
		case "numactl":
			f = f[1:]
			for len(f) > 0 && strings.HasPrefix(f[0], "-") {
				opt := f[0]
				f = f[1:]
				if numactlValue[opt] && len(f) > 0 {
					f = f[1:]
				}
			}
		case "nice":
			f = f[1:]
			if len(f) > 1 && f[0] == "-n" {
				f = f[2:]
			} else if len(f) > 0 && strings.HasPrefix(f[0], "-") {
				f = f[1:]
			}
		case "env":
			f = f[1:]
			for len(f) > 0 && (strings.Contains(f[0], "=") || strings.HasPrefix(f[0], "-")) {
				f = f[1:]
			}
		default:
			return f
		}
	}
	return f
}

// commandContext is the --ctx-size / -c value in a backend command, after any
// launch wrapper; 0 when there is none.
func commandContext(cmd string) int {
	f := skipLaunchWrappers(strings.Fields(cmd))
	n, _ := strconv.Atoi(commandFlag(strings.Join(f, " "), "--ctx-size", "-c"))
	return max(n, 0)
}

// backendContext is the context window model id's running backend reported,
// or 0 if none has (or its launch has changed since).
func (r *Router) backendContext(id string) int {
	s := r.cfg().Stanza(id)
	if s == nil {
		return 0
	}
	r.metaMu.Lock()
	defer r.metaMu.Unlock()
	if e, ok := r.backendCtx[id]; ok && e.command == s.Command {
		return e.n
	}
	return 0
}

// probeUnknownContexts asks each running text backend whose context the
// config does not give (no context_length, no --ctx-size: a Strata backend,
// say) for its window, once per backend start. It is called when metadata is
// about to be published (/v1/models, /_router/status), never on the request
// path, so a load costs no extra backend request. The answer lands in the
// background and shows on the next read.
func (r *Router) probeUnknownContexts() {
	cfg := r.cfg()
	for _, id := range cfg.StanzaIDs() {
		s := cfg.Stanza(id)
		if s == nil || !textAPIType(s.APIType) || s.ContextLength > 0 || commandContext(s.Command) > 0 {
			continue
		}
		r.mu.Lock()
		m := r.managed[instanceKey(id, 0)]
		r.mu.Unlock()
		if m == nil || m.State() != StateRunning {
			continue
		}
		ready := m.readyTime()
		r.metaMu.Lock()
		if r.ctxProbed == nil {
			r.ctxProbed = map[string]time.Time{}
		}
		done := r.ctxProbed[id].Equal(ready)
		r.ctxProbed[id] = ready
		r.metaMu.Unlock()
		if !done {
			go r.probeBackendContext(id, s.Command, m.proxy())
		}
	}
}

// probeBackendContext asks one backend for its context window: llama.cpp and
// Strata answer /props, llama.cpp and vLLM /v1/models. A failure just leaves
// the context unknown.
func (r *Router) probeBackendContext(id, command, base string) {
	ctx := context.Background()
	n := 0
	var props struct {
		Settings struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
	}
	if getJSON(ctx, base+"/props", "", backendCtxProbeTimeout, &props) == nil {
		n = props.Settings.NCtx
	}
	if n <= 0 {
		var models struct {
			Data []struct {
				MaxModelLen int `json:"max_model_len"`
				Meta        struct {
					NCtx int `json:"n_ctx"`
				} `json:"meta"`
			} `json:"data"`
		}
		if getJSON(ctx, base+"/v1/models", "", backendCtxProbeTimeout, &models) == nil && len(models.Data) > 0 {
			n = cmpOrInt(models.Data[0].Meta.NCtx, models.Data[0].MaxModelLen)
		}
	}
	if n <= 0 {
		return
	}
	r.metaMu.Lock()
	if r.backendCtx == nil {
		r.backendCtx = map[string]backendCtx{}
	}
	r.backendCtx[id] = backendCtx{n: n, command: command}
	r.metaMu.Unlock()
}

func cmpOrInt(a, b int) int {
	if a > 0 {
		return a
	}
	return b
}

// deployedContext is a local stanza's usable context: the stanza's
// context_length, else what the running backend reported, else --ctx-size in
// its command. A hub's lab limit is never used: it is not this deployment.
func (r *Router) deployedContext(id string, s *config.Stanza) int {
	// A running variant reports its own context; a stopped model the full one's.
	if ls := r.launchStanza(id, s); ls != s {
		if ls.ContextLength > 0 {
			return ls.ContextLength
		}
		if n := commandContext(ls.Command); n > 0 {
			return n
		}
	}
	if s.ContextLength > 0 {
		return s.ContextLength
	}
	if n := r.backendContext(id); n > 0 {
		return n
	}
	return commandContext(s.Command)
}

// modalities derives a stanza's input and output modalities from its api_type
// and capabilities; nil for a type with no clear answer (rerank).
func modalities(s *config.Stanza) (in, out []string) {
	has := func(c string) bool { return slices.Contains(s.Capabilities, c) }
	add := func(list []string, ok bool, m string) []string {
		if ok {
			return append(list, m)
		}
		return list
	}
	switch s.APIType {
	case "", config.APITypeChat, config.APITypeDecision:
		in = add(add(add([]string{"text"}, has("vision"), "image"), has("audio_in"), "audio"), has("video_in"), "video")
		out = add([]string{"text"}, has("audio_out"), "audio")
	case config.APITypeEmbedding:
		in = add([]string{"text"}, has("vision"), "image")
		out = []string{"embeddings"}
	case config.APITypeImage:
		in = add([]string{"text"}, has("img2img") || has("inpaint"), "image")
		out = []string{"image"}
	case config.APITypeVideo:
		in = add([]string{"text"}, has("img2img"), "image")
		out = []string{"video"}
	case config.APITypeSpeech:
		in, out = []string{"text"}, []string{"audio"}
	case config.APITypeTranscription:
		in, out = []string{"audio"}, []string{"text"}
	case config.APITypeRealtime:
		in, out = []string{"text", "audio"}, []string{"text", "audio"}
	}
	return in, out
}

// supportedParameters is the stanza's own list, else, for a text model, the
// parameters every OpenAI-compatible chat server here takes, plus those the
// router itself applies (sampling defaults) and those its capabilities add.
func supportedParameters(s *config.Stanza) []string {
	if len(s.SupportedParameters) > 0 {
		return s.SupportedParameters
	}
	if !textAPIType(s.APIType) {
		return nil
	}
	out := []string{"max_tokens", "temperature", "top_p", "stop"}
	keys := make([]string, 0, len(s.SamplingDefaults))
	for k := range s.SamplingDefaults {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out = append(out, keys...)
	if slices.Contains(s.Capabilities, "tools") {
		out = append(out, "tools", "tool_choice")
	}
	if slices.Contains(s.Capabilities, "reasoning") || len(s.ThinkingLevels) > 0 {
		out = append(out, "reasoning", "include_reasoning")
	}
	if len(s.ThinkingLevels) > 0 {
		out = append(out, "reasoning_effort")
	}
	var dedup []string
	for _, p := range out {
		if !slices.Contains(dedup, p) {
			dedup = append(dedup, p)
		}
	}
	return dedup
}

// localPublishedMeta is a local stanza's deployment metadata.
func (r *Router) localPublishedMeta(id string, s *config.Stanza) *PublishedMeta {
	m := &PublishedMeta{
		MaxCompletionTokens: s.MaxCompletionTokens,
		ThinkingLevels:      s.ThinkingLevels,
		SupportedParameters: supportedParameters(s),
	}
	if textAPIType(s.APIType) || s.APIType == config.APITypeEmbedding || s.APIType == config.APITypeRerank {
		m.ContextLength = r.deployedContext(id, s)
	}
	m.InputModalities, m.OutputModalities = modalities(s)
	if len(s.SamplingDefaults) > 0 {
		m.DefaultParameters = s.SamplingDefaults
	}
	m.HFRepo, _ = hubRepos(r.cfg().Catalog, id, s)
	return m
}

// localModelMeta is every shared stanza's metadata, advertised to peers.
func (r *Router) localModelMeta() map[string]*PublishedMeta {
	cfg := r.cfg()
	out := map[string]*PublishedMeta{}
	for _, id := range cfg.StanzaIDs() {
		if s := cfg.Stanza(id); s != nil && s.Shared() {
			out[id] = r.localPublishedMeta(id, s)
		}
	}
	return out
}

// addPublishedMeta writes m's fields onto a /v1/models row. top_provider
// repeats the limits for clients that read OpenRouter's nested form.
func addPublishedMeta(rec map[string]any, m *PublishedMeta) {
	if m == nil {
		return
	}
	tp := map[string]any{}
	if m.ContextLength > 0 {
		rec["context_length"] = m.ContextLength
		tp["context_length"] = m.ContextLength
	}
	if m.MaxCompletionTokens > 0 {
		rec["max_completion_tokens"] = m.MaxCompletionTokens
		tp["max_completion_tokens"] = m.MaxCompletionTokens
	}
	if len(tp) > 0 {
		rec["top_provider"] = tp
	}
	if len(m.InputModalities) > 0 || len(m.OutputModalities) > 0 {
		rec["architecture"] = map[string]any{"input_modalities": m.InputModalities, "output_modalities": m.OutputModalities}
	}
	if len(m.ThinkingLevels) > 0 {
		rec["thinking_levels"] = m.ThinkingLevels
	}
	if len(m.SupportedParameters) > 0 {
		rec["supported_parameters"] = m.SupportedParameters
	}
	if len(m.DefaultParameters) > 0 {
		rec["default_parameters"] = m.DefaultParameters
	}
	if m.HFRepo != "" {
		if meta, ok := rec["meta"].(map[string]any); ok {
			if mr, ok := meta["modelrouter"].(map[string]any); ok {
				mr["hf_repo"] = m.HFRepo
			}
		}
	}
}

// publishedMeta is a /v1/models row's metadata: the stanza's for a local row,
// else what the first fresh peer serving it advertises.
func (r *Router) publishedMeta(ms ModelStatus) *PublishedMeta {
	if ms.Origin == "local" {
		if s := r.cfg().Stanza(ms.ID); s != nil {
			return r.localPublishedMeta(ms.ID, s)
		}
		return nil
	}
	for _, p := range r.PeerList() {
		if m := r.discoveredMeta(p.Name, ms.ID); m != nil {
			return m
		}
		t, _, fresh := r.peers.Entry(p.Name)
		if t != nil && fresh && t.ModelMeta[ms.ID] != nil {
			return t.ModelMeta[ms.ID]
		}
	}
	return nil
}

// requestThinkingLevel is the reasoning effort a request body asks for, as
// reasoning_effort or OpenRouter's reasoning.effort.
func requestThinkingLevel(obj map[string]json.RawMessage) string {
	var level string
	if json.Unmarshal(obj["reasoning_effort"], &level) == nil && level != "" {
		return level
	}
	var nested struct {
		Effort string `json:"effort"`
	}
	if json.Unmarshal(obj["reasoning"], &nested) == nil {
		return nested.Effort
	}
	return ""
}

// applySamplingDefaults sets each of s's sampling defaults that a generation
// request's JSON body leaves out. A field the client sent, even as null, is
// kept. The body is otherwise passed on byte for byte: the new fields are
// spliced in after the opening brace. It reports false only when the body
// could not be read, after writing the error.
func (r *Router) applySamplingDefaults(w http.ResponseWriter, req *http.Request, s *config.Stanza) bool {
	if len(s.SamplingDefaults) == 0 && len(s.ThinkingSamplingDefaults) == 0 {
		return true
	}
	if req.Body == nil || req.Method != http.MethodPost || !slices.Contains(generationPaths, req.URL.Path) {
		return true
	}
	ct := req.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/") || strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
		return true
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, samplingBodyMaxBytes+1))
	if err != nil {
		r.writeBodyError(w, req, err)
		return false
	}
	setBody := func(b []byte) {
		req.Body = io.NopCloser(bytes.NewReader(b))
		req.ContentLength = int64(len(b))
		req.TransferEncoding = nil
	}
	if len(raw) > samplingBodyMaxBytes {
		// Too big to rewrite: send it on as it came.
		req.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(raw), req.Body), req.Body}
		return true
	}
	var obj map[string]json.RawMessage
	trimmed := bytes.TrimLeft(raw, " \t\r\n")
	if len(trimmed) == 0 || trimmed[0] != '{' || json.Unmarshal(raw, &obj) != nil {
		setBody(raw)
		return true
	}
	want := map[string]float64{}
	for k, v := range s.SamplingDefaults {
		want[k] = v
	}
	if level := requestThinkingLevel(obj); level != "" {
		for k, v := range s.ThinkingSamplingDefaults[level] {
			want[k] = v
		}
	}
	keys := make([]string, 0, len(want))
	for k := range want {
		if _, sent := obj[k]; !sent {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		setBody(raw)
		return true
	}
	sort.Strings(keys)
	var add bytes.Buffer
	for i, k := range keys {
		if i > 0 {
			add.WriteByte(',')
		}
		add.WriteString(strconv.Quote(k))
		add.WriteByte(':')
		add.WriteString(strconv.FormatFloat(want[k], 'g', -1, 64))
	}
	if len(obj) > 0 {
		add.WriteByte(',')
	}
	lead := len(raw) - len(trimmed)
	out := make([]byte, 0, len(raw)+add.Len())
	out = append(out, raw[:lead+1]...)
	out = append(out, add.Bytes()...)
	out = append(out, raw[lead+1:]...)
	setBody(out)
	return true
}
