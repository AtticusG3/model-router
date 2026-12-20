package config

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var portMacroRe = regexp.MustCompile(`\{port\}|\$\{PORT\}`)

// capabilityAPIType restricts certain capability flags to a single api_type.
var capabilityAPIType = map[string]string{
	"duration":   APITypeVideo,
	"resolution": APITypeVideo,
	"seed":       APITypeVideo,
	"img2img":    APITypeImage,
	"inpaint":    APITypeImage,
}

// BackendPath is path as the backend serves it, after path_rewrite.
func (s *Stanza) BackendPath(path string) string {
	for _, rw := range s.PathRewrite {
		if rest, ok := strings.CutPrefix(path, rw.From); ok {
			return rw.To + rest
		}
	}
	return path
}

// SlotCount is the in-flight request cap for this stanza. Always >= 1.
func (s *Stanza) SlotCount() int {
	if s == nil || s.Slots <= 0 {
		return 1
	}
	return s.Slots
}

// Shared reports whether peers may see and request this model.
func (s *Stanza) Shared() bool { return s.Share == nil || *s.Share }

// CPUOnly reports whether the stanza runs with no GPU: `device: cpu` (a CPU
// speech or transcription backend, usually with vram_mb: 0). It never takes a
// GPU reservation and is never evicted to free VRAM it does not hold.
func (s *Stanza) CPUOnly() bool {
	return strings.EqualFold(strings.TrimSpace(s.Device), "cpu")
}

// LaunchEqual reports whether a backend started from s is the same process a
// backend started from o would be: same command, env and ports. Routing, TTL,
// hold, slots, filters and the rest are not part of the launch.
func (s *Stanza) LaunchEqual(o *Stanza) bool {
	return s.Command == o.Command && s.rawCommand == o.rawCommand && s.Port == o.Port &&
		slices.Equal(s.Env, o.Env) && slices.Equal(s.InstancePorts, o.InstancePorts) &&
		s.VariantName == o.VariantName
}

// InstanceCount is the maximum number of concurrent copies. Always >= 1.
func (s *Stanza) InstanceCount() int {
	if s == nil || s.MaxInstances <= 1 {
		return 1
	}
	return s.MaxInstances
}

// InstancePort is the backend port of instance n.
func (s *Stanza) InstancePort(n int) int {
	if n > 0 && n < len(s.InstancePorts) {
		return s.InstancePorts[n]
	}
	return s.Port
}

// Render returns the command and env for instance n placed on gpu. gpu < 0
// (no telemetry yet) falls back to the first GPU the device field lists.
func (s *Stanza) Render(n, gpu int) (string, []string) {
	if gpu < 0 {
		gpu = 0
		if idxs, _, _ := ParseDevice(s.Device); len(idxs) > 0 {
			gpu = idxs[0]
		}
	}
	port := strconv.Itoa(s.InstancePort(n))
	g := strconv.Itoa(gpu)
	cmd := s.Command
	if s.rawCommand != "" {
		cmd = portMacroRe.ReplaceAllString(s.rawCommand, port)
	}
	cmd = strings.ReplaceAll(cmd, "{gpu}", g)
	var env []string
	for _, e := range s.Env {
		e = strings.ReplaceAll(e, "{gpu}", g)
		env = append(env, portMacroRe.ReplaceAllString(e, port))
	}
	return cmd, env
}

// ParseDevice reads a stanza device field. split is true for a comma list
// (one model across every listed GPU); a pipe list or a single index is a
// set of candidates for single-GPU placement. Empty, or "cpu", returns no
// indexes (a GPU-less stanza).
func ParseDevice(device string) (idxs []int, split bool, err error) {
	device = strings.TrimSpace(device)
	if device == "" {
		return nil, false, nil
	}
	if strings.EqualFold(device, "cpu") {
		// A CPU-only backend: no GPU index, nothing to place.
		return nil, false, nil
	}
	sep := "|"
	if strings.Contains(device, ",") {
		if strings.Contains(device, "|") {
			return nil, false, fmt.Errorf("device %q mixes ',' and '|'", device)
		}
		sep = ","
		split = true
	}
	seen := map[int]bool{}
	for _, part := range strings.Split(device, sep) {
		d := strings.ToLower(strings.TrimSpace(part))
		d = strings.TrimPrefix(d, "cuda")
		d = strings.TrimPrefix(d, "gpu:")
		var idx int
		if _, err := fmt.Sscanf(d, "%d", &idx); err != nil || strconv.Itoa(idx) != d {
			return nil, false, fmt.Errorf("device %q: bad GPU %q", device, part)
		}
		if seen[idx] {
			continue
		}
		seen[idx] = true
		idxs = append(idxs, idx)
	}
	return idxs, split && len(idxs) > 1, nil
}

// validateAndNormalize validates one stanza's fields, applies defaults,
// allocates its primary port, and expands command macros.
func (s *Stanza) validateAndNormalize(idx int, reserved map[int]bool, nextPort *int) error {
	if s.ModelID == "" {
		return fmt.Errorf("stanza %d: model_id is required", idx)
	}
	if strings.Contains(s.ModelID, "#") {
		return fmt.Errorf("stanza %q: model_id must not contain '#' (reserved for instance ids)", s.ModelID)
	}
	if s.Match.BodyField != "" && s.Match.PathPrefix != "" {
		return fmt.Errorf("stanza %q: match.body_field and match.path_prefix are mutually exclusive", s.ModelID)
	}
	if s.Command == "" {
		return fmt.Errorf("stanza %q: command is required", s.ModelID)
	}
	s.APIType = cmp.Or(s.APIType, APITypeChat)
	if err := validateEnum(s.ModelID, "api_type", s.APIType, APITypes); err != nil {
		return err
	}
	s.PeerSpill = cmp.Or(s.PeerSpill, PeerSpillAuto)
	if err := validateEnum(s.ModelID, "peer_spill", s.PeerSpill, PeerSpills); err != nil {
		return err
	}
	for _, c := range s.Capabilities {
		if err := validateEnum(s.ModelID, "capability", c, Capabilities); err != nil {
			return err
		}
		if reqType, ok := capabilityAPIType[c]; ok && s.APIType != reqType {
			return fmt.Errorf("stanza %q: capability %q is only valid with api_type: %s", s.ModelID, c, reqType)
		}
	}
	if s.Job != nil {
		if err := s.Job.validate(s); err != nil {
			return err
		}
	}
	if s.ImagePipeline != nil {
		if err := s.ImagePipeline.validate(s); err != nil {
			return err
		}
	}
	s.HealthCheck = cmp.Or(s.HealthCheck, DefaultHealthCheck)
	if s.SpinUpSeconds == 0 {
		s.SpinUpSeconds = DefaultSpinUp
	}
	if err := s.validatePlacement(); err != nil {
		return err
	}
	if s.MaxRequestBodyMB < 0 || s.MaxRequestBodyMB > MaxRequestBodyMBLimit {
		return fmt.Errorf("stanza %q: max_request_body_mb must be between 0 and %d", s.ModelID, MaxRequestBodyMBLimit)
	}
	if s.RequestTimeoutSeconds < 0 {
		return fmt.Errorf("stanza %q: request_timeout_seconds must not be negative", s.ModelID)
	}
	if err := s.validateModelMeta(); err != nil {
		return err
	}
	if err := validateTypedEnum(s, APITypeSpeech, "clone_mode", &s.CloneMode, CloneModeRefAudio, CloneModes); err != nil {
		return err
	}
	if err := validateTypedEnum(s, APITypeDecision, "decision_style", &s.DecisionStyle, DecisionStyleSystemOne, DecisionStyles); err != nil {
		return err
	}
	for _, rw := range s.PathRewrite {
		if !strings.HasPrefix(rw.From, "/") || !strings.HasPrefix(rw.To, "/") {
			return fmt.Errorf("stanza %q: path_rewrite from and to must both start with /", s.ModelID)
		}
	}
	customProxy := s.Proxy != ""
	if s.Port == 0 {
		for reserved[*nextPort] {
			*nextPort++
		}
		s.Port = *nextPort
		*nextPort++
	}
	if s.Proxy == "" {
		s.Proxy = fmt.Sprintf("http://127.0.0.1:%d", s.Port)
	}
	if s.ModelPath != "" {
		s.Command = strings.ReplaceAll(s.Command, "{model_path}", s.ModelPath)
		s.Command = strings.ReplaceAll(s.Command, "{model}", s.ModelPath)
	}
	s.rawCommand = s.Command
	s.Command = portMacroRe.ReplaceAllString(s.Command, strconv.Itoa(s.Port))
	if s.Slots <= 0 {
		s.Slots = parallelFromCommand(s.Command)
	}
	if s.InstanceCount() > 1 {
		if customProxy {
			return fmt.Errorf("stanza %q: max_instances > 1 cannot use a custom proxy", s.ModelID)
		}
		if !s.usesMacro(portMacroRe.MatchString) {
			return fmt.Errorf("stanza %q: max_instances > 1 needs {port} in command or env", s.ModelID)
		}
	}
	return s.buildVariants()
}

func (j *Job) validate(s *Stanza) error {
	j.Adapter = cmp.Or(j.Adapter, JobAdapterOpenAI)
	if err := validateEnum(s.ModelID, "job.adapter", j.Adapter, JobAdapters); err != nil {
		return err
	}
	if s.APIType != APITypeVideo {
		return fmt.Errorf("stanza %q: job is only valid with api_type: video", s.ModelID)
	}
	return nil
}

func (p *ImagePipeline) validate(s *Stanza) error {
	if err := p.expand(); err != nil {
		return fmt.Errorf("stanza %q: %w", s.ModelID, err)
	}
	if s.APIType != APITypeImage {
		return fmt.Errorf("stanza %q: image_pipeline is only valid with api_type: image", s.ModelID)
	}
	if p.Caption != "" && !slices.Contains(ImageCaptionFormats, p.Caption) {
		return fmt.Errorf("stanza %q: image_pipeline caption %q is not valid; use one of %s",
			s.ModelID, p.Caption, strings.Join(ImageCaptionFormats, ", "))
	}
	if p.RetryBlocked < 0 {
		return fmt.Errorf("stanza %q: image_pipeline retry_blocked must not be negative", s.ModelID)
	}
	if p.RetryBlocked > MaxRetryBlocked {
		return fmt.Errorf("stanza %q: image_pipeline retry_blocked must be at most %d", s.ModelID, MaxRetryBlocked)
	}
	if p.Enhancer != nil && p.Enhancer.Model == "" {
		return fmt.Errorf("stanza %q: image_pipeline enhancer needs a model", s.ModelID)
	}
	return nil
}

// validatePlacement checks the device field against {gpu} use and replicas.
func (s *Stanza) validatePlacement() error {
	idxs, split, err := ParseDevice(s.Device)
	if err != nil {
		return fmt.Errorf("stanza %q: %w", s.ModelID, err)
	}
	if s.CPUOnly() {
		// No card to place, so no {gpu} or device-shape rules apply.
		return nil
	}
	hasGPU := s.usesMacro(func(v string) bool { return strings.Contains(v, "{gpu}") })
	if split && hasGPU {
		return fmt.Errorf("stanza %q: {gpu} names one GPU but device %q splits across several", s.ModelID, s.Device)
	}
	if split && s.InstanceCount() > 1 {
		return fmt.Errorf("stanza %q: max_instances > 1 needs single-GPU placement, not device %q", s.ModelID, s.Device)
	}
	// A choice of GPUs is meaningless unless the backend is told which one won.
	choice := !split && (len(idxs) > 1 || (len(idxs) == 0 && s.InstanceCount() > 1))
	if choice && !hasGPU {
		return fmt.Errorf("stanza %q: device %q picks a GPU at load time; use {gpu} in command or env (e.g. CUDA_VISIBLE_DEVICES={gpu})", s.ModelID, s.Device)
	}
	return nil
}

// usesMacro reports whether match is true for the command or any env entry.
func (s *Stanza) usesMacro(match func(string) bool) bool {
	if match(cmp.Or(s.rawCommand, s.Command)) {
		return true
	}
	return slices.ContainsFunc(s.Env, match)
}

// parallelFromCommand reads llama.cpp --parallel / -np from a backend
// command. Last occurrence wins. Missing or unparsable → 1.
func parallelFromCommand(cmd string) int {
	fields := strings.Fields(cmd)
	n := 0
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		var rest string
		switch {
		case f == "--parallel" || f == "-np":
			if i+1 >= len(fields) {
				continue
			}
			rest = fields[i+1]
			i++
		case strings.HasPrefix(f, "--parallel="):
			rest = strings.TrimPrefix(f, "--parallel=")
		case strings.HasPrefix(f, "-np="):
			rest = strings.TrimPrefix(f, "-np=")
		default:
			continue
		}
		var v int
		if _, err := fmt.Sscanf(rest, "%d", &v); err == nil && v > 0 {
			n = v
		}
	}
	if n <= 0 {
		return 1
	}
	return n
}
