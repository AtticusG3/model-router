package config

import (
	"fmt"
	"net/netip"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// The api_type vocabulary a stanza may declare. An empty api_type is chat.
// The list is shared by config validation, /v1/models, the operator UI and the
// model-less route default, so a typo fails at load instead of silently
// hiding the model from the Playground.
const (
	APITypeChat          = "chat"
	APITypeEmbedding     = "embedding"
	APITypeRerank        = "rerank"
	APITypeImage         = "image"
	APITypeSpeech        = "speech"
	APITypeTranscription = "transcription"
	APITypeRealtime      = "realtime"
	// APITypeVideo is the async video job api_type.
	APITypeVideo    = "video"
	APITypeAudioGen = "audio_gen"
	// APITypeDecision is a prefill-only decision model: a state and typed
	// questions in, a probability per option out (ADR 0004).
	APITypeDecision = "decision"

	// JobAdapterOpenAI proxies the /v1/videos job API unchanged. JobAdapterSDCpp
	// translates it onto sd-server's /sdcpp/v1 job API.
	JobAdapterOpenAI = "openai"
	JobAdapterSDCpp  = "sdcpp"

	// PeerSpillAuto spills a blocked or busy local target to a peer at once.
	// PeerSpillOnFailure keeps the request local until the model fails to
	// start hard or the admit wait runs out. PeerSpillNever is on_failure
	// except that a hard start failure is returned instead of spilled.
	PeerSpillAuto      = "auto"
	PeerSpillOnFailure = "on_failure"
	PeerSpillNever     = "never"

	// The field shape a speech backend takes a cloned reference in. ref_audio is
	// vLLM-Omni/OpenAI (data URI plus ref_text); speaker_ref_b64 is llama-server
	// (raw base64 plus lang).
	CloneModeRefAudio      = "ref_audio"
	CloneModeSpeakerRefB64 = "speaker_ref_b64"

	// DecisionStyleSystemOne is the System One wire shape (POST /v1/systemone),
	// passed through unchanged.
	DecisionStyleSystemOne = "systemone"

	// Hub modes for Catalog.Hub.
	HubOff         = "off"
	HubHuggingFace = "huggingface"
	HubModelScope  = "modelscope"
	HubBoth        = "both"

	// APIKeysEnv names the environment variable that adds API keys.
	APIKeysEnv = "MODEL_ROUTER_API_KEYS"
)

// Defaults and limits applied by Load/Parse when fields are unset.
const (
	DefaultListen               = "0.0.0.0:18080"
	DefaultHealthCheck          = "/health"
	DefaultSpinUp               = 60
	DefaultPoll                 = 2
	DefaultPeerSync             = 5
	DefaultPeerStale            = 15
	DefaultDiscoveryInterval    = 30
	DefaultDiscoveryMaxInterval = 600
	DefaultStartPort            = 5800
	// DefaultAdmitTimeout applies when admit_timeout_seconds is unset.
	DefaultAdmitTimeout = 60 * time.Second
	// DefaultMaxRequestBodyMB caps a request body when max_request_body_mb is unset.
	DefaultMaxRequestBodyMB = 256
	// DefaultVoiceMaxMB and DefaultVoiceMaxSeconds cap a voice clip when
	// voice_max_mb / voice_max_seconds are unset.
	DefaultVoiceMaxMB      int64 = 10
	DefaultVoiceMaxSeconds       = 60
	// MaxRequestBodyMBLimit (1 TiB) keeps the cap in bytes, plus one for the
	// over-cap probe read, well inside int64.
	MaxRequestBodyMBLimit = 1 << 20
	// MaxRetryBlocked caps image_pipeline retry_blocked so one client request
	// cannot hold a model through a long run of blocked generations.
	MaxRetryBlocked = 5

	defaultJobTableCap    = 256
	defaultJobTTL         = time.Hour
	defaultHubRefresh     = 86400
	defaultHFBase         = "https://huggingface.co"
	defaultModelScopeBase = "https://modelscope.cn"
)

var (
	// APITypes is every value a stanza's api_type may take, in the order errors
	// list them.
	APITypes = []string{
		APITypeChat, APITypeEmbedding, APITypeRerank, APITypeImage,
		APITypeSpeech, APITypeTranscription, APITypeRealtime, APITypeVideo, APITypeAudioGen,
		APITypeDecision,
	}

	// PeerSpills is every value a stanza's peer_spill may take.
	PeerSpills = []string{PeerSpillAuto, PeerSpillOnFailure, PeerSpillNever}

	// JobAdapters is every value a stanza's job.adapter may take.
	JobAdapters = []string{JobAdapterOpenAI, JobAdapterSDCpp}

	// CloneModes is every value a stanza's clone_mode may take.
	CloneModes = []string{CloneModeRefAudio, CloneModeSpeakerRefB64}

	// DecisionStyles is every value a stanza's decision_style may take.
	DecisionStyles = []string{DecisionStyleSystemOne}

	// Capabilities are the optional capability flags a stanza may declare. The
	// video flags describe the optional video playground fields the model accepts.
	// video_in marks a chat model that takes video_url content parts natively; a
	// vision model without it gets sampled frames from the Playground instead.
	Capabilities = []string{"vision", "video_in", "audio_in", "audio_out", "tools", "reasoning", "duration", "resolution", "seed", "img2img", "inpaint"}

	// imagePipelinePresets are the names image_pipeline accepts as a bare string.
	// sd-server runs the standard image checks; ideogram4 adds ideogram4-format
	// caption enhancement.
	imagePipelinePresets = []string{"sd-server", "ideogram4"}

	// ImageCaptionFormats are the names image_pipeline.caption accepts, besides
	// the empty string (no caption step). Each one has a prompt profile in the
	// router.
	ImageCaptionFormats = []string{"ideogram4", "z-image", "z-anime", "krea2", "flux2-klein", "flux3-klein", "qwen-image-2.1", "fibo-2.0"}

	// DefaultDiscoveryPorts are the router ports the scan probes when the
	// discovery ports key is absent.
	DefaultDiscoveryPorts = []int{18080, 8081, 8082}
)

// Match describes how an incoming request is resolved to this stanza.
// body_field and path_prefix are mutually exclusive (discriminated like SPEC).
type Match struct {
	// BodyField is the JSON body field holding the model id (OpenAI-style).
	BodyField string `yaml:"body_field"`
	// PathPrefix is a URL path prefix used to match requests with no model in
	// the body (sd.cpp/A1111-style). When several stanzas share a prefix, the
	// one with PathDefault=true is the fallback.
	PathPrefix string `yaml:"path_prefix"`
	// PathDefault marks this stanza as the fallback for its path_prefix when
	// the request body carries no model field.
	PathDefault bool `yaml:"path_default"`
}

// Job selects the adapter in front of a stanza's own async job API. Empty
// adapter means openai (the backend already speaks /v1/videos).
type Job struct {
	Adapter string `yaml:"adapter"`
}

// ImagePipeline is a stanza's image request pipeline. The YAML value is either
// a preset name (sd-server or ideogram4, see SPEC.md) or a map; a preset is
// shorthand for the map it names. Only api_type: image may set it.
type ImagePipeline struct {
	// Caption is the caption format a prompt is enhanced into, or "" for no
	// caption step.
	Caption string `yaml:"caption"`
	// Enhancer names the model and timeout used by a caption step.
	Enhancer *ImageEnhancer `yaml:"enhancer"`
	// RetryBlocked is how many times a blocked response may be retried, 0 for
	// no retry.
	RetryBlocked int `yaml:"retry_blocked"`

	// preset is the bare-string form, expanded by Parse so an unknown name is
	// reported with the stanza id.
	preset string
}

// ImageEnhancer is the model that turns a prompt into a caption.
type ImageEnhancer struct {
	Model          string `yaml:"model"`
	TimeoutSeconds int    `yaml:"timeout_seconds"`
}

// UnmarshalYAML accepts a preset name or a map.
func (p *ImagePipeline) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode && value.Tag != "!!null" {
		return value.Decode(&p.preset)
	}
	type plain ImagePipeline
	return value.Decode((*plain)(p))
}

// expand replaces a preset with the fields it stands for.
func (p *ImagePipeline) expand() error {
	if p.preset == "" {
		return nil
	}
	switch p.preset {
	case "sd-server":
	case "ideogram4":
		if p.Caption == "" {
			p.Caption = "ideogram4"
		}
	default:
		return fmt.Errorf("unknown image_pipeline preset %q; must be one of %s",
			p.preset, strings.Join(imagePipelinePresets, ", "))
	}
	p.preset = ""
	return nil
}

// PathRewrite is one path_rewrite entry: a path that starts with From is sent
// to the backend with From replaced by To.
type PathRewrite struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

// Stanza is one model this node can serve. See SPEC.md.
type Stanza struct {
	ModelID string `yaml:"model_id"`
	Name    string `yaml:"name"`
	// Family overrides the model family the catalog guesses from the id and
	// name (a family id such as qwen, mistral or flux). UI metadata only.
	Family string `yaml:"family"`
	// Params and Owner are the model's parameter count (e.g. "27B") and maker,
	// shown in the catalog. They win over catalog.hub. UI metadata only.
	Params string `yaml:"params"`
	Owner  string `yaml:"owner"`
	// HFRepo and ModelScopeRepo are the model's "owner/name" repo on Hugging
	// Face and ModelScope, read by catalog.hub. UI metadata only.
	HFRepo         string `yaml:"hf_repo"`
	ModelScopeRepo string `yaml:"modelscope_repo"`
	// Command is the backend command. {port} / ${PORT} are replaced with the
	// stanza's port; {model} / {model_path} with the stanza's ModelPath.
	// {gpu} is left in place and filled with the GPU index chosen at spawn
	// time (see Render).
	Command string `yaml:"command"`
	// ModelPath is substituted into {model} / {model_path} in Command (optional;
	// fleet commands usually embed absolute paths already).
	ModelPath string `yaml:"model_path"`
	// VramMB is the VRAM reservation (worst case) used for admission control.
	VramMB int64 `yaml:"vram_mb"`
	// Device pins the stanza to a GPU (e.g. "CUDA0", "CUDA1", "0"). A comma
	// list ("0,1,2") reserves every listed GPU and splits vram_mb by free
	// VRAM, so a resident on one card keeps its bytes and emptier cards take
	// a larger share. A pipe list ("1|2") places the model on any one of the
	// listed GPUs, chosen at load time; Command or Env must then use {gpu}.
	// Empty means "auto": any one GPU on the node.
	Device string `yaml:"device"`
	// MaxInstances lets the router run up to this many copies of the model,
	// each on its own port and placed like a fresh load. Extra copies only
	// start when every running copy has its slots busy and a GPU fits the
	// copy without evicting anything. 0 or 1 = a single instance.
	MaxInstances int `yaml:"max_instances"`
	// SpinUpSeconds is how long to wait for health before declaring failure.
	SpinUpSeconds int `yaml:"spin_up_seconds"`
	// APIType is one of APITypes. Empty means chat. It is UI metadata, and it
	// gives a model-less request its default route (see SPEC.md); a request
	// that names a model, or an explicit match.path_prefix, still wins.
	APIType string `yaml:"api_type"`
	// Capabilities lists what the backend supports (vision, audio_in,
	// audio_out, tools, reasoning, and for video models duration, resolution,
	// seed). Published in /v1/models and /_router/status. A vision chat model
	// (started with an --mmproj) is still api_type: chat plus
	// capabilities: [vision].
	Capabilities []string `yaml:"capabilities"`
	Match        Match    `yaml:"match"`
	// HealthCheck is the URL path polled for readiness. Default "/health".
	HealthCheck string `yaml:"health_check"`
	// IdleTTLSeconds unloads a running instance after this many idle seconds
	// (see Router.SweepStale). 0 = resident: the sweep never touches it, but
	// a load that needs the VRAM still can, if it is not mid-request.
	IdleTTLSeconds int `yaml:"idle_ttl_seconds"`
	// HoldSeconds keeps a model resident for this long after it becomes healthy,
	// even if another request needs its VRAM. A cold model with a long warm-up
	// (e.g. a one-off calibration) would otherwise be evicted the instant it
	// reports healthy but before a client can reach it. 0 = no hold.
	HoldSeconds int `yaml:"hold_seconds"`
	// Pin keeps the stanza resident no matter what: it is never evicted, not
	// even as a last resort when another load needs its VRAM. A load that
	// cannot fit without disturbing it fails instead. Use for a model a
	// service depends on continuously (e.g. a review worker's backend).
	Pin bool `yaml:"pin"`
	// Unlisted is accepted for llama-swap configs. Listing ignores it: the
	// mesh catalog shows every available model id once.
	Unlisted bool `yaml:"unlisted"`
	// Env are extra "KEY=value" environment variables for the backend process.
	Env []string `yaml:"env"`
	// Port is the fixed port the backend listens on. 0 = auto-allocate from
	// Config.StartPort in config order.
	Port int `yaml:"port"`
	// Proxy overrides the upstream URL; default "http://127.0.0.1:{port}".
	Proxy string `yaml:"proxy"`
	// Aliases are alternative model ids that resolve to this stanza (like
	// llama-swap's aliases). Needed so peer references like "digger/coding-model"
	// resolve to the node's actual coding stanza. Not listed in /v1/models.
	Aliases []string `yaml:"aliases"`
	// Slots is the local concurrency cap (llama.cpp --parallel). 0 in YAML
	// means derive from --parallel / -np in Command; missing flag → 1.
	Slots int `yaml:"slots"`
	// ImagePipeline runs the image request pipeline for this stanza: request
	// rewriting, one response retry and response headers. Only api_type: image
	// may set it. See SPEC.md.
	ImagePipeline *ImagePipeline `yaml:"image_pipeline"`
	// Job selects the adapter in front of this stanza's async job API. Only
	// api_type: video may set it; openai (the default) proxies /v1/videos
	// unchanged, sdcpp translates it onto sd-server's /sdcpp/v1 job API.
	Job *Job `yaml:"job"`
	// MaxRequestBodyMB overrides the top-level max_request_body_mb for this
	// stanza. 0 = inherit.
	MaxRequestBodyMB int `yaml:"max_request_body_mb"`
	// PeerSpill controls whether a request for this local model may walk to a
	// peer when it cannot run here. auto (default) does so as soon as local
	// room is blocked or every slot is busy. on_failure waits for local
	// admission and the load, then walks only after a hard start failure or
	// an admit timeout. never is on_failure except that a hard start failure
	// is answered locally instead of walked.
	PeerSpill string `yaml:"peer_spill"`
	// Share advertises this model (and its filter-set ids) to peers. nil when
	// the key is absent (default true); false keeps it off the mesh and makes
	// this node refuse peer-proxied requests for it.
	Share *bool `yaml:"share"`
	// PathRewrite swaps a request path prefix for the backend's own before
	// the request is proxied to a local instance; the first matching from
	// wins. For a backend that serves an OpenAI route under another path.
	PathRewrite []PathRewrite `yaml:"path_rewrite"`
	// RequestTimeoutSeconds cuts one proxied request to a local instance off
	// after this many seconds (504). 0 = no limit: the router itself never
	// times out a request in flight, however long the audio.
	RequestTimeoutSeconds int `yaml:"request_timeout_seconds"`
	// ContextLength is the usable context window of this deployment, published
	// on /v1/models. 0 = read it from the backend once it runs, else from
	// --ctx-size / -c in Command. See SPEC.md, Model metadata.
	ContextLength int `yaml:"context_length"`
	// MaxCompletionTokens is the most output tokens one request may ask for
	// here. 0 = unknown, not published.
	MaxCompletionTokens int `yaml:"max_completion_tokens"`
	// ThinkingLevels lists the reasoning efforts the model accepts (one of
	// ThinkingLevels each), published on /v1/models.
	ThinkingLevels []string `yaml:"thinking_levels"`
	// SupportedParameters replaces the request parameter list /v1/models
	// derives from the api_type and capabilities.
	SupportedParameters []string `yaml:"supported_parameters"`
	// SamplingDefaults are recommended sampling values, keyed by request field
	// (SamplingKeys). Each is applied to a generation request only when the
	// request omits that field. Empty = off.
	SamplingDefaults map[string]float64 `yaml:"sampling_defaults"`
	// ThinkingSamplingDefaults override SamplingDefaults for a request that
	// asks for one of ThinkingLevels; still set-if-absent.
	ThinkingSamplingDefaults map[string]map[string]float64 `yaml:"thinking_sampling_defaults"`
	// GenerationConfig is a Hugging Face generation_config.json read at config
	// load; its sampling values fill SamplingDefaults keys the stanza leaves out.
	GenerationConfig string `yaml:"generation_config"`
	// Variants are smaller launches of the same model (a lower quant or a
	// shorter context), largest first. When the stanza itself will not fit
	// without evicting a model that is not stale, the router starts the first
	// variant that fits instead. See SPEC.md, Variants.
	Variants []VariantSpec `yaml:"variants"`

	// variants are the parsed Variants as full stanzas (see Variant), and
	// VariantName is a derived stanza's own name ("" on the stanza itself).
	variants    []*Stanza
	VariantName string `yaml:"-"`
	// CloneMode is the field shape a speech backend takes a library voice's
	// reference in: ref_audio (data URI plus ref_text) or speaker_ref_b64
	// (raw base64 plus lang). Empty means ref_audio.
	CloneMode string `yaml:"clone_mode"`
	// DecisionStyle is the wire contract a decision backend speaks. Only
	// api_type: decision may set it; empty means systemone.
	DecisionStyle string `yaml:"decision_style"`

	// InstancePorts holds the backend port of each instance; [0] is Port.
	// Derived by Parse from MaxInstances.
	InstancePorts []int `yaml:"-"`
	// rawCommand is Command before {port} substitution, so extra instances
	// can be rendered on their own ports.
	rawCommand string
}

// Peer is another node (or plain OpenAI-compatible upstream) that can serve
// models we don't have locally.
type Peer struct {
	Name string `yaml:"name"`
	// Kind is "router" (has a /_router control API) or "openai" (proxy-only,
	// e.g. openrouter). Default "router".
	Kind    string   `yaml:"kind"`
	BaseURL string   `yaml:"base_url"`
	Models  []string `yaml:"models"`
	// BodyField is the JSON body field holding the model id on this peer's
	// stanzas. The router rewrites this field to the peer-local model id
	// before proxying. Default "model".
	BodyField string `yaml:"body_field"`
	// APIKeyEnv names the environment variable holding this peer's own API
	// key, sent to it as Authorization: Bearer. The client's credentials are
	// never forwarded to a peer. Empty = no key.
	APIKeyEnv string `yaml:"api_key_env"`
	// DiscoverModels (openai peers) adds models from the peer's own model
	// list, fetched at start-up and every DiscoverSeconds. Only ids matching
	// Include (required) and no Exclude pattern are added, so a hosted
	// catalogue never floods /v1/models. Models is still served as well.
	DiscoverModels bool `yaml:"discover_models"`
	// Include and Exclude are path.Match globs over model ids.
	Include []string `yaml:"include"`
	Exclude []string `yaml:"exclude"`
}

// APIKey is the peer's own key, read from APIKeyEnv at call time; "" if none.
func (p *Peer) APIKey() string {
	if p == nil || p.APIKeyEnv == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv(p.APIKeyEnv))
}

// Telemetry tunes the GPU poll and peer sync loops.
type Telemetry struct {
	PollSeconds     int `yaml:"poll_seconds"`
	PeerSyncSeconds int `yaml:"peer_sync_seconds"`
	// PeerStaleSeconds: cached peer telemetry older than this is treated as
	// unknown and the peer is excluded from candidate selection.
	PeerStaleSeconds int `yaml:"peer_stale_seconds"`
}

// Discovery scans the local network for router peers at startup and on a
// backoff timer. Enabled is nil when the key is absent (default on).
type Discovery struct {
	Enabled *bool `yaml:"enabled"`
	// Ports are the router ports probed on every scanned address.
	Ports []int `yaml:"ports"`
	// Subnets are the CIDRs to scan. Empty scans each private IPv4 /24 of
	// this host's non-loopback interfaces.
	Subnets []string `yaml:"subnets"`
	// Exclude drops addresses (CIDR or bare IP) from the scan.
	Exclude []string `yaml:"exclude"`
	// IntervalSeconds is the first gap between scans; it doubles to
	// MaxIntervalSeconds while nothing changes. Default 30 / 600.
	IntervalSeconds    int `yaml:"interval_seconds"`
	MaxIntervalSeconds int `yaml:"max_interval_seconds"`

	// Networks and Excluded are Subnets and Exclude parsed by Parse.
	Networks []netip.Prefix `yaml:"-"`
	Excluded []netip.Prefix `yaml:"-"`
}

// Security gates clients on public addresses. Loopback, private LAN and
// Tailscale clients never need a key.
type Security struct {
	// APIKeys are the keys a public client may present. The env var
	// MODEL_ROUTER_API_KEYS (comma separated) adds to this list. With no keys,
	// public requests are refused.
	APIKeys []string `yaml:"api_keys"`
	// TrustedProxies are CIDRs or exact IPs whose X-Forwarded-For / X-Real-IP
	// headers are believed. Any other peer's forwarded headers are ignored.
	TrustedProxies []string `yaml:"trusted_proxies"`

	// ProxyPrefixes is TrustedProxies parsed by Parse.
	ProxyPrefixes []netip.Prefix `yaml:"-"`
}

// Catalog configures Hugging Face / ModelScope hub metadata for the Model catalog.
type Catalog struct {
	// Hub is off (default), huggingface, modelscope or both (Hugging Face
	// first, ModelScope as the fallback).
	Hub            string `yaml:"hub"`
	HFBase         string `yaml:"hf_base"`
	ModelScopeBase string `yaml:"modelscope_base"`
	// ModelScopeFallback also tries a stanza's Hugging Face repo id on ModelScope.
	ModelScopeFallback bool `yaml:"modelscope_fallback"`
	// HubTokenEnv names the env var holding a Hugging Face token. The token is
	// read at request time and sent to Hugging Face only.
	HubTokenEnv       string `yaml:"hub_token_env"`
	HubRefreshSeconds int    `yaml:"hub_refresh_seconds"`
	// CacheFile keeps the last good hub data across restarts; empty = memory only.
	CacheFile string `yaml:"cache_file"`
}

// Config is the whole per-node configuration file.
type Config struct {
	Security Security `yaml:"security"`
	// Listen is the router's own bind address, e.g. "0.0.0.0:18080".
	Listen string `yaml:"listen"`
	// StartPort is the base for auto-allocated stanza ports.
	StartPort int `yaml:"start_port"`
	// ReservedPorts are ports the router must never auto-allocate (sidecars).
	ReservedPorts []int    `yaml:"reserved_ports"`
	Stanzas       []Stanza `yaml:"stanzas"`
	Peers         []Peer   `yaml:"peers"`
	// HeadroomMB is memory left unbooked on every GPU. Admission and every
	// published free figure subtract it; vram_mb is unchanged. Default 0.
	HeadroomMB int64 `yaml:"headroom_mb"`
	// PauseStateFile keeps operator pauses (POST /_router/pause) across
	// restarts. Empty = pauses live in memory only.
	PauseStateFile string `yaml:"pause_state_file"`
	// PeerDiscoverSeconds is how often openai peers with discover_models are
	// listed again. Default 3600.
	PeerDiscoverSeconds int `yaml:"peer_discover_seconds"`
	// AdmitTimeoutSeconds caps how long a request waits for local GPU room
	// (re-trying peers meanwhile) before it gets 503 with Retry-After.
	// Default 60.
	AdmitTimeoutSeconds int `yaml:"admit_timeout_seconds"`
	// StreamLoadProgress writes loading updates into a streaming chat response
	// while the chosen local backend spins up. Default false.
	StreamLoadProgress bool `yaml:"stream_load_progress"`
	// MaxRequestBodyMB caps the request body the router will read for any
	// stanza (a stanza may override it). Over the cap the client gets 413
	// before any model is loaded. Default 256.
	MaxRequestBodyMB int `yaml:"max_request_body_mb"`
	// VoiceDir enables the router voice library: a cloned voice is one WAV
	// clip and one JSON sidecar in this directory. Empty disables the library
	// and leaves /v1/audio/voices to the speech backends.
	VoiceDir string `yaml:"voice_dir"`
	// VoiceMaxMB and VoiceMaxSeconds cap an uploaded clip. 0 = the defaults
	// (10 MB, 60 s).
	VoiceMaxMB      int64 `yaml:"voice_max_mb"`
	VoiceMaxSeconds int   `yaml:"voice_max_seconds"`
	// JobTableMax caps the async job table; a full table drops its oldest
	// finished job. Default 256.
	JobTableMax int `yaml:"job_table_max"`
	// JobTTLMinutes is the longest the router holds a model for one async job
	// that never reports an end state. Default 60.
	JobTTLMinutes int `yaml:"job_ttl_minutes"`
	// SessionMaxMinutes closes a realtime websocket session that stays open
	// longer, with close code 1001. 0 (default) means no cap.
	SessionMaxMinutes int `yaml:"session_max_minutes"`
	// Preload is a list of stanza ids to load at startup.
	Preload   []string  `yaml:"preload"`
	Telemetry Telemetry `yaml:"telemetry"`
	Catalog   Catalog   `yaml:"catalog"`
	Discovery Discovery `yaml:"discovery"`
	// OTel is the optional OpenTelemetry trace export; see otel.go.
	OTel OTel `yaml:"otel"`
	// Activity configures the Activity page's on-disk history and which
	// callers never have bodies captured. See SPEC.md, Activity store.
	Activity Activity `yaml:"activity"`

	// Derived lookups (populated by Load).
	stanzaByID map[string]*Stanza
	aliasByID  map[string]*Stanza
	peerByName map[string]*Peer
	// maxBodyBytes is the largest cap any stanza accepts, so the matcher can
	// bound a read before it knows which stanza matched.
	maxBodyBytes int64
}

// VariantSpec is one smaller launch of a stanza's model. Fields left empty
// take the stanza's value.
type VariantSpec struct {
	Name          string   `yaml:"name"`
	Command       string   `yaml:"command"`
	Env           []string `yaml:"env"`
	VramMB        int64    `yaml:"vram_mb"`
	ContextLength int      `yaml:"context_length"`
}

// Activity configures the Activity log beyond its in-memory ring.
type Activity struct {
	// Store keeps finished rows and captures in an append-only JSON-lines
	// file so they survive a restart. Off (nil) by default.
	Store *ActivityStore `yaml:"store"`
	// NoCapture lists callers whose request and response bodies are never
	// stored: not in memory, not on disk. Their rows still show timing and
	// token counts.
	NoCapture NoCapture `yaml:"no_capture"`
}

// ActivityStore is the on-disk Activity history.
type ActivityStore struct {
	// Path is the JSON-lines file. Required. Rotated files sit beside it as
	// <path>.1, <path>.2 ...
	Path string `yaml:"path"`
	// MaxMB caps the store's total size on disk, oldest file dropped first.
	// Default 500.
	MaxMB int64 `yaml:"max_mb"`
	// MaxAgeDays drops rows older than this. Default 14.
	MaxAgeDays int `yaml:"max_age_days"`
}

// NoCapture names callers whose bodies are never stored.
type NoCapture struct {
	// KeyEnvs names environment variables, each holding one API key. A
	// request that presents any of these keys is not captured. The keys are
	// read when the config loads and never logged or published.
	KeyEnvs []string `yaml:"key_envs"`
	// Sources are CIDRs or exact IPs; a request from one (the client address
	// after trusted_proxies) is not captured.
	Sources []string `yaml:"sources"`
	// Peers are node names; a request a peer proxied here is not captured.
	Peers []string `yaml:"peers"`

	// Keys and SourcePrefixes are KeyEnvs and Sources parsed by Parse.
	Keys           []string       `yaml:"-"`
	SourcePrefixes []netip.Prefix `yaml:"-"`
}
