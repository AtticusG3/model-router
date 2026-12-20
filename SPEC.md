# Model Router: SPEC

> **Last reviewed:** 2026-12-22

Internal tool. Not a public repo. Replaces llama-swap fleet-wide (Nomad, Buster,
Nugget, Digger, Gareth's homelab). One static binary, same build on every node.
Per-node behaviour comes from one YAML config.

`docs/vram-fit-ladder.md` is how to choose a shared `model_id` and fit a weight
on a GPU. `PLAN.md` is the fleet survey that produced this design. Where they
disagree with this file, this file and the code win.

## Credits

Process-supervision patterns (spawn, log capture, crash/restart, health-check
polling, port allocation) are adapted from **mostlygeek/llama-swap**. Where
code is copied directly rather than reimplemented, the source file carries a
comment crediting llama-swap and its licence.

The sd.cpp backend integration (API surface, request/response shape) is
built against **leejet/stable-diffusion.cpp**, credited in the same way
wherever its API contract shapes the code directly.

## Goals

- Replace llama-swap on every node with one backend-agnostic router.
- No central point of failure: each node is a full instance. It does not
  report to a separate control plane.
- A node fully serves any model in its own stanza catalog even if every other
  node and the LAN are unreachable.
- Cross-node placement when the local node cannot serve the request (model
  not local, local GPUs cannot admit it, or every local slot is busy). The
  client still talks to the node it hit; that node reverse-proxies.
- Backend-agnostic: llama-server (stock or TurboQuant), sd.cpp, and any other
  process are the same thing to the router: a command, a VRAM budget, a
  health check, and a way to match an incoming request to a `model_id`.

## Non-goals

- No distributed consensus (Raft, etc.). Each node is the only authority for
  its own GPUs. See Admission control.
- Peers are configured statically, plus an optional LAN scan that discovers
  router peers at startup and on a backoff timer. Discovery never changes a
  configured entry; it only adds peers the config does not name.
- No auth or TLS between nodes. LAN-only trust. Revisit before any exposure
  beyond the current network.
- No node autoscaling.
- No killing of an in-flight generation. A request that is mid-proxy holds
  the model until it finishes, and so does a running async job (see Async
  jobs).
- No sub-path rewrite of a third-party WebUI bundle. The operator UI is
  embedded in the binary at `/ui/`. `/upstream/{model_id}/` proxies to a
  local backend with that prefix stripped, on the router's own port.

## Identity

The mesh lists and routes by `model_id`. The same architecture, finetune, and
size share one id on every node that can run it, including when the quant
differs. A different finetune is a different id. One stanza per `model_id`
per node.

Aliases are other ids that resolve to that stanza (legacy client names such
as `coding-pool` or `daily-driver`). They are not separate catalog rows.

`unlisted` is accepted so old llama-swap configs still parse. The catalog
lists every local stanza anyway.

## What runs in the binary

1. **Stanza catalog**: the local YAML, listing every model this node can run, plus
   peers and preload.
2. **Process supervisor**: spawns, health-polls, restarts, and stops one
   backend process per instance.
3. **GPU poller**: `nvidia-smi` only (no pynvml, so the binary stays
   dependency-free). One sick GPU does not hide the others: enumerate with
   `-L`, then query each index.
4. **Admission ledger**: per-GPU VRAM reservations. Lives only on this node.
5. **HTTP API**: OpenAI-compatible and sd.cpp passthrough, control routes,
   and the embedded operator UI.
6. **Peer client**: pulls peer telemetry, calls `POST /_router/load`, then
   reverse-proxies the client request.

Startup order: parse config, bind HTTP, poll GPUs once (so preload sees real
free VRAM), then preload in config order while the API is already up.
Shutdown stops accepting work, then unloads every local model.

## Config

One file per node (`-config`, default `/opt/ai/config/model-router.yaml`).
`-listen` overrides `listen`. `-node` overrides the advertised node name
(default hostname). `-check` validates and prints the derived catalog,
including extra-instance ports, then exits.

### Placeholder addresses in git

Tracked configs carry **placeholder addresses**: the LAN /24 as `10.99.0.x`,
tailnet hosts as `203.0.113.x`, last octet preserved. Production nodes run a
real-address `/opt/ai/config/model-router.yaml`, and `internal/config/addresses_test.go`
ensures real private addresses are never committed to git.

```yaml
listen: 0.0.0.0:18080
start_port: 5800          # base for auto-allocated ports
reserved_ports: [8081, 6333]
headroom_mb: 0            # MB left unbooked on every GPU; default 0
pause_state_file: ""      # optional: keeps operator pauses across restarts
activity:                 # optional; see Activity store
  store:                  # off unless set
    path: /var/lib/model-router/activity.jsonl
    max_mb: 500           # default 500
    max_age_days: 14      # default 14
  no_capture:             # callers whose bodies are never kept
    key_envs: []          # env vars, each holding one API key
    sources: []           # CIDRs or IPs (client address after trusted_proxies)
    peers: []             # node names
peer_discover_seconds: 3600  # how often discover_models peers are listed again
max_request_body_mb: 256  # cap on one request body; over it is 413 before any load; default 256
voice_dir: /opt/ai/state/voices  # enables the router voice library; empty = backend voices only
voice_max_mb: 10          # cap on one library clip; default 10
voice_max_seconds: 60     # cap on one library clip's play length; default 60
job_table_max: 256        # async jobs remembered; a full table drops the oldest finished one; default 256
job_ttl_minutes: 60       # longest one async job holds its model; default 60
session_max_minutes: 0    # close a realtime session open longer (code 1001); 0 = no cap (default)
preload: [intent-model]   # load at startup; restored in config order if evicted

telemetry:
  poll_seconds: 2         # nvidia-smi
  peer_sync_seconds: 5    # pull GET /_router/telemetry
  peer_stale_seconds: 15  # older than this → peer is not a candidate

catalog:                  # see "Catalog metadata" under Operator UI; all optional
  hub: off                # off | huggingface | modelscope | both (Hugging Face first, ModelScope fallback)
  hf_base: https://huggingface.co
  modelscope_base: https://modelscope.cn
  modelscope_fallback: false  # also try a stanza's Hugging Face id on ModelScope
  hub_token_env: HF_TOKEN # name of an env var only; its value goes to Hugging Face only and is never logged
  hub_refresh_seconds: 86400
  cache_file: ""          # e.g. /var/lib/model-router/hub-metadata.json; empty = memory only

stanzas:
  - model_id: qwopus-27b-fusion
    name: "Qwopus 27B fusion"
    aliases: [coding-model]
    command: "/opt/ai/bin/llama-server -m {model_path} --port {port} --parallel 2"
    env: ["CUDA_VISIBLE_DEVICES={gpu}"]
    model_path: /opt/ai/models/qwopus.gguf   # optional; fills {model} and {model_path}
    vram_mb: 18000
    device: "1|2"          # see Placement
    max_instances: 2       # 0 or 1 = one copy
    slots: 2               # 0 = read --parallel / -np from command, else 1
    spin_up_seconds: 60    # 0 = default 60
    api_type: chat         # see api_type below; empty means chat
    capabilities: [vision] # optional: vision, video_in, audio_in, audio_out, tools, reasoning; video: duration, resolution, seed
    family: qwen           # optional: catalog family icon; default is a guess from the id, then the name
    params: 27B            # optional: catalog parameter count; wins over the hub
    owner: Example Labs    # optional: catalog owner; default is the hub, then the family's owner
    hf_repo: Example-Org/Qwopus-27B-GGUF  # optional: Hugging Face repo for catalog.hub
    modelscope_repo: ""    # optional: ModelScope repo for catalog.hub
    match:
      body_field: model    # XOR path_prefix
    health_check: /health
    idle_ttl_seconds: 600  # 0 = resident, never swept
    hold_seconds: 0        # seconds after healthy during which eviction skips it
    peer_spill: auto       # auto | on_failure | never; see Local below
    share: true            # false keeps this model off the mesh; see Peer
    max_request_body_mb: 256  # optional: override the top-level body cap
    context_length: 0      # optional: usable context published on /v1/models; 0 = backend, then --ctx-size
    max_completion_tokens: 0      # optional: output cap published on /v1/models; 0 = not published
    thinking_levels: []    # optional: minimal | low | medium | high | xhigh
    supported_parameters: []      # optional: replaces the derived list on /v1/models
    sampling_defaults: {temperature: 0.6, top_p: 0.95, top_k: 20}  # optional: set-if-absent; see Model metadata
    thinking_sampling_defaults:   # optional: per thinking level, over sampling_defaults
      high: {temperature: 1.0}
    generation_config: ""  # optional: HF generation_config.json; fills sampling_defaults keys left out
    variants:              # optional: smaller launches, largest first; see Variants
      - {name: q4-64k, command: "... -m q4.gguf --ctx-size 65536 --port {port}", vram_mb: 18000}
    port: 5901             # 0 = next free port from start_port
    proxy: ""              # default http://127.0.0.1:{port}; forbidden when max_instances > 1

  - model_id: sdxl-turbo
    command: "/opt/ai/bin/sd-server -m /opt/ai/models/sdxl.gguf --listen-ip 127.0.0.1 --listen-port {port}"
    vram_mb: 9000
    api_type: image
    image_pipeline: sd-server  # preset or map; see below
    match:
      path_prefix: /sdapi/v1
      path_default: true   # fallback when the body has no model id
    health_check: /v1/models # sd-server has no /health; no shim needed
    idle_ttl_seconds: 300

  - model_id: stt-large
    command: "/opt/ai/bin/stt-server --port {port}"
    vram_mb: 0             # CPU-only: no card, no reservation, never evicted
    device: cpu
    api_type: transcription
    slots: 1               # a transcription stanza never overbooks its slots
    request_timeout_seconds: 0   # 0 = no limit; else 504 after this long
    clone_mode: ref_audio  # speech only: ref_audio (default) or speaker_ref_b64
    path_rewrite:          # optional; the backend's own path for a client path
      - {from: /v1/audio/transcriptions, to: /inference}

  - model_id: kev-9b
    command: "/home/kevyn/infra/llama.cpp-olala/build/bin/llama-server --model /opt/ai/models/decision/Kev-9B-BF16.gguf --port {port}"
    vram_mb: 17000
    api_type: decision
    decision_style: systemone  # decision only; systemone (the default) is the one value

peers:
  - name: digger
    kind: router           # router | openai
    base_url: http://10.99.0.36:8082
    models: [sdxl-turbo, qwen3-embedding-4b]  # optional: telemetry catalog adds to it
    body_field: model      # field rewritten to the peer-local id before proxy
    api_key_env: ""        # optional: env var with this peer's own key (sent as Bearer)
  - name: openrouter
    kind: openai           # proxy only; no /_router, no telemetry
    base_url: https://openrouter.ai/api/v1
    models: [some-upstream-id]
    api_key_env: OPENROUTER_API_KEY  # client credentials are never forwarded to a peer
    discover_models: false # optional (openai only): add models from the peer's own list
    include: []            # required with discover_models: globs over model ids, "*" crosses "/"
    exclude: []            # optional: globs dropped after include

discovery:
  enabled: true            # false makes no scan connections
  ports: [18080, 8081, 8082]
  subnets: []              # empty: each private IPv4 /24 on this host
  exclude: []              # CIDRs or bare IPs to skip
  interval_seconds: 30     # first gap; doubles to max while nothing changes
  max_interval_seconds: 600
```

`match.body_field` and `match.path_prefix` are mutually exclusive. A stanza
with neither matches JSON field `model`. The matcher always understands
`model` as well, so a normal OpenAI body still resolves. Several image
stanzas may share one `path_prefix`; at most one of them is `path_default`.

`api_type` is one of `chat`, `embedding`, `rerank`, `image`, `speech`,
`transcription`, `realtime`, `video`, `audio_gen`, `decision`. Empty means `chat`. An
unknown value is a load error that lists the valid values, so a typo is caught
by `-check` instead of silently hiding the model. `-check` prints the type per
stanza.

`capabilities` is an optional list per stanza from `vision`, `video_in`,
`audio_in`, `audio_out`, `tools`, `reasoning`; an unknown flag is a load error.
`video_in` means the chat backend takes `video_url` content parts itself; the
Playground sends a vision model without it sampled frames instead. Video
models add `duration`, `resolution` and `seed` when they accept those request
fields; image models add `img2img` (accepts `/sdapi/v1/img2img` with a source
image) and `inpaint` (accepts a mask, so the Playground offers Outpaint). A
flag on the wrong `api_type` is a load error. Every flag is published in
`/v1/models` and `/_router/status` as a `capabilities` array that is always
present, including when it is empty, so a model with no flags is not read as
"unknown". A catalog row also carries `path_default` when its stanza is the
one a request with no model name lands on, so the Playground gates Edit and
Outpaint on that stanza. The Image tab how-to is
[docs/playground/image-editing.md](docs/playground/image-editing.md). A vision chat model (started
with an `--mmproj`) stays `api_type: chat` and adds `capabilities: [vision]`.

### Outpaint

`POST /sdapi/v1/img2img` accepts an extra `outpaint` object on any
`api_type: image` stanza, with or without an `image_pipeline`:

```json
{"init_images": ["<base64>"], "prompt": "empty beach at dusk",
 "denoising_strength": 0.95, "outpaint": {"preset": "16:9"}}
```

The router decodes `init_images[0]`, pads it with mid grey (`128,128,128`),
builds a same-size mask (white = fill, black = keep), sets `width`/`height` to
the padded canvas, attaches `mask` and removes `outpaint` before the backend
sees the request. `preset` takes `1.5x`, `2x` or a ratio such as `16:9`; explicit
`top`/`bottom`/`left`/`right` pixels are the alternative and are mutually
exclusive with `preset`. Caps: 4096 px per side, 8192 px on the result. The
maths is in `internal/router/outpaint.go`; it runs before the img2img body
checks, so a curl client and the Playground take the same path.

`image_pipeline` (only on `api_type: image`) runs the image request handling on
the node that owns the stanza, for requests from local clients and for requests
proxied in from peers. It is a preset name or a map:

```yaml
image_pipeline: sd-server   # the sd-server checks
image_pipeline: ideogram4   # sd-server plus ideogram4-format caption enhancement
image_pipeline:
  caption: "" | ideogram4 | z-image | z-anime | krea2 | flux2-klein | flux3-klein | qwen-image-2.1 | fibo-2.0   # caption format; "" = no caption step
  enhancer: {model: enhancer-model, timeout_seconds: 30}
  retry_blocked: 0-5         # blocked retries; 0 disables, the default
```

`caption` names a prompt profile (`internal/router/imageprompt_*.go`), so a
model family adds a file and an allow-list entry; an unknown name is a load
error. `z-image`, `z-anime`, `krea2`, `flux2-klein`, `flux3-klein`, `qwen-image-2.1` and `fibo-2.0` have no bare preset name; use the map form. The serving node advertises the format in its telemetry,
so a peer spill prefers copies that run the same pipeline. The enhancer names
the model and timeout the caption step uses. `sd-server` and `ideogram4` are
the presets; an unknown preset, or `image_pipeline` on a stanza that is not
`api_type: image`, fails load with a message naming the valid values.

Every preset runs the img2img body checks on `POST /sdapi/v1/img2img` with a
JSON object body: a missing or empty `init_images`, or an `init_images[0]`
that is not base64 PNG, JPEG or WEBP (a data-URL prefix is allowed), gets 400
`{"error": "..."}` with `X-SD-Shim: reject` and never reaches the backend. A
data-URL first init is sent as plain base64, and an absent or empty
`extra_images` gets a copy of it. Other bodies and paths pass through.

Every `image_pipeline` stanza also runs the LoRA warm-up: the router warms
sd-server's LoRA cache when the backend becomes ready and before a request
whose body names a LoRA, and retries one `invalid lora path` reply after
warming again. A stanza with `retry_blocked` resends a blocked `txt2img` reply
with a new random seed up to that many times, and `X-SD-Shim-Blocked-Retries`
says how many retries ran.

`caption: ideogram4` rewrites the prompt of a `POST /sdapi/v1/txt2img` into an
ideogram4 JSON caption, as the shim's `--prompt-enhance` does. A body with
`"enhance_prompt": false`, an empty prompt, or a prompt that is already a JSON
object passes through untouched. The router asks `enhancer.model` (default: the
first running chat model that is not an embedding or rerank model) for a
caption on the body's `width` by `height` canvas, through its own serving path,
so the call queues and spills like any chat request. It only uses a model that
is running locally or offered by a fresh peer, and never starts one: a load
could evict the image model. The reply must be a valid caption; bboxes are sent
y-first (`[y_min, x_min, y_max, x_max]`), element keys follow the spec order,
and `style_description` is kept only when the prompt asks for a style. The
whole step has one budget, `enhancer.timeout_seconds` (default 20); the chat
request is cancelled when it runs out. On any failure the prompt goes out
verbatim in the template caption (`high_level_description` and one element
`desc` set to it, bbox `[200,200,800,800]`). The reply carries
`X-SD-Shim-Prompt-Original` and `X-SD-Shim-Prompt-Enhanced` (percent-encoded)
and `X-SD-Shim-Prompt-Source: enhancer | template`, and the Activity capture
notes the caption sent.

`caption: z-image` runs the same step, with the same skip rules, enhancer
lookup, budget, cancel and headers, but asks for natural-language prose
instead of a JSON caption: one detailed paragraph (about 80 to 200 words)
covering subject, setting, framing for the canvas, lighting, colours and
style, with any on-image text copied exactly inside English double quotes and
no quality tags. The reply must be non-empty prose, not a JSON object, and
must keep every double-quoted span of the original prompt word for word. On
any failure the original prompt goes out verbatim (the body is not rewritten)
with `X-SD-Shim-Prompt-Source: original`; it is never wrapped in the ideogram4
template. `negative_prompt` and img2img requests are left alone. The research
behind the profile is in
[`docs/research/z-image-prompt-style.md`](docs/research/z-image-prompt-style.md).

`caption: z-anime` is the same prose step with its own system prompt, for the
Z-Anime fine-tune, which wants descriptive sentences rather than tag lists.
The enhancer turns a short prompt or a booru-style tag list into one paragraph
(about 60 to 160 words) with the character first, then setting, framing,
lighting and colour, in illustration terms, closing with one short style
sentence; quality, score and rating tags are dropped. Skip rules, reply check,
headers and the verbatim fallback (`X-SD-Shim-Prompt-Source: original`) are
the same as `z-image`. img2img is left alone. The research is in
[`docs/research/z-anime-prompt-style.md`](docs/research/z-anime-prompt-style.md).

`caption: krea2` is the same prose step with its own system prompt, for Krea 2
Turbo, which wants natural-language prose. Following the vendor's expansion
rules, the enhancer writes one paragraph (about 50 to 150 words, never more
than 250) with the subject and action first and each subject's attributes kept
beside it, then setting, framing for the canvas, lighting, palette and one
style or medium. It keeps every subject, colour and spatial relationship, adds
no objects or text that were not asked for, only polishes a prompt that is
already detailed, and copies on-image text exactly inside English double
quotes. Skip rules, reply check, headers and the verbatim fallback
(`X-SD-Shim-Prompt-Source: original`) are the same as `z-image`. img2img is
left alone. It is enabled only on `krea-2-turbo`; the character creator and
Ostris edit stanzas stay unenhanced. The research is in
[`docs/research/krea2-prompt-style.md`](docs/research/krea2-prompt-style.md).

`caption: flux2-klein` is the same prose step with its own system prompt, for
FLUX.2 Klein, which does no prompt upsampling of its own and wants
novelist-style prose. The enhancer writes one English paragraph (about 40 to
120 words) with the subject and action first, then setting, details and
framing for the canvas, the lighting (source, direction, quality, colour
temperature) and a closing "Style: ... Mood: ..." sentence. It copies on-image
text exactly inside English double quotes, keeps hex colour codes tied to
their object, phrases exclusions positively, and adds no weights, quality tags
or negative prompt. Skip rules, reply check, headers and the verbatim fallback
(`X-SD-Shim-Prompt-Source: original`) are the same as `z-image`. img2img,
which carries Klein's edit instructions, is left alone. The research is in
[`docs/research/flux2-klein-prompt-style.md`](docs/research/flux2-klein-prompt-style.md).

`caption: fibo-2.0` is structured, like `ideogram4`, but in Bria's VGL caption
format, which Fibo 2.0 is trained on. The enhancer turns a plain txt2img prompt
into one VGL JSON object: `short_description`, `objects`,
`background_setting`, `lighting`, `aesthetics`,
`photographic_characteristics`, `style_medium`, `text_render`, `context` and
`artistic_style`, in that order. The reply must carry a non-empty
`short_description`, `background_setting` and `style_medium`, `lighting` and
`aesthetics` objects, a `description` on every `objects` entry and a `text` on
every `text_render` entry, and must keep every double-quoted span of the
prompt word for word in some string value. Only text the prompt asks to show
goes in `text_render`; a quoted name or style reference is not drawn. Keys outside the schema, empty top-level values
and `aesthetic_score` / `preference_score` are dropped, and the caption is
sent as compact JSON. Skip rules (including a prompt that is already a JSON
object), budget and headers are the same as `ideogram4`. On any failure the
original prompt goes out verbatim (`X-SD-Shim-Prompt-Source: original`); it is
never wrapped in the ideogram4 template. img2img and inpaint are left alone:
an edit caption describes the source image, which the text-only enhancer never
sees, and sd-server wraps a plain edit instruction itself. It is enabled on
the tracked `fibo-2.0-edit-turbo` stanzas, where it only acts on Generate
(txt2img) requests. The research is in
[`docs/research/fibo-2.0-prompt-style.md`](docs/research/fibo-2.0-prompt-style.md).
`caption: flux3-klein` is the same prose step with its own system prompt, for
FLUX.3 Image Klein. The vendor says Klein is trained on the captions its prompt
upsampler writes and should not get a prompt as typed, so the enhancer follows
the upsampler's text-to-image rules: one self-contained caption in the
generative voice (about 100 to 350 words) covering framing for the canvas,
subject, setting, lighting, colours and style, describing what is there rather
than what is absent, with on-image text copied exactly inside English double
quotes and no added text. Skip rules, reply check, headers and the verbatim
fallback (`X-SD-Shim-Prompt-Source: original`) are the same as `z-image`.
img2img is left alone, because the vendor's edit captions need the reference
image and the enhancer is text-only. It is separate from the `flux2-klein`
profile. The research is in
[`docs/research/flux3-klein-prompt-style.md`](docs/research/flux3-klein-prompt-style.md).
`caption: qwen-image-2.1` is the same prose step with its own system prompt,
for Qwen-Image 2.1, following the vendor's text-to-image rewriter. The
enhancer writes one long English paragraph (about 300 to 500 words) in an
observing voice, opening with "The image is a <vertical, wide or square>
<style> <medium> of <subject>, <background and palette>." It lists every
piece of on-image text in reading order, copied exactly inside English double
quotes and kept in its own script, keeps the vendor's RGBA opening sentences
when a request starts with them, and adds no text, aspect ratio, quality
boosters or negative prompt. Skip rules, headers and the verbatim fallback
(`X-SD-Shim-Prompt-Source: original`) are the same as `z-image`. The reply
check is the `z-image` one plus two rules: text inside `“…”` or `「…」` in the
prompt must also appear word for word, and a prompt that opens with the RGBA
trigger (one or both sentences) needs a reply that opens with the same
sentences. img2img and edits are left alone. It is enabled only on
`qwen-image-2.1`; `qwen-image-edit-2511` stays unenhanced. The research is in
[`docs/research/qwen-image-2.1-prompt-style.md`](docs/research/qwen-image-2.1-prompt-style.md).

A bare sd-server stanza needs no shim: run it with `--listen-ip 127.0.0.1
--listen-port {port}` and `health_check: /v1/models` (sd-server has no
`/health`). The Python shim in `deploy/` stays supported for nodes that still
wrap sd-server with it; a prompt the router already turned into a caption is a
JSON object, so the shim leaves it alone.

The request body kept in Activity is the client's original, even when a
pipeline step rewrites it; a step can attach notes (for example the rewritten
prompt) that are listed with the capture. A response step may add headers or
ask for one retry.

`job` selects the adapter in front of a stanza's async job API. It is only
valid on `api_type: video`. `adapter` is `openai` (the default, the backend
speaks `/v1/videos` itself) or `sdcpp` (sd-server's `/sdcpp/v1` job routes).
An unknown adapter is a load error that lists the valid values. See Async
jobs.

An `api_type` gives a model-less request a default route. The type serves these
API paths:

| api_type | paths |
|----------|-------|
| `speech` | `/v1/audio/speech` (and `/v1/audio/speech/batch`), `/v1/audio/voices` |
| `transcription` | `/v1/audio/transcriptions`, `/v1/audio/translations` |
| `realtime` | `/v1/realtime` |
| `video` | `/v1/videos` |
| `audio_gen` | `/v1/audio/generations` |
| `image` | `/v1/images/*`, `/sdapi/v1/*` |
| `embedding` | `/v1/embeddings` |
| `rerank` | `/v1/rerank` |
| `decision` | `/v1/systemone` (and its `/permute` and `/separate` variants) |

When a request reaches one of those paths with no `model`, the router serves it
with the stanza of that type marked `path_default: true`, or with the only
stanza of that type. Several candidates and no default is a `400` that names
them. At most one stanza per `api_type` may be `path_default`, whatever its
`path_prefix`; a second is a load error. A stanza's explicit `match.path_prefix` still wins over this fallback.

Command and env macros: `{port}` or `${PORT}`, `{model}` or `{model_path}`,
and `{gpu}` (the index chosen at spawn). A multi-instance stanza needs
`{port}` in the command or env. A device that is a choice of cards needs
`{gpu}`.

`model_id` and aliases must not contain `#`. That character marks instance
keys (`model#2`). Instance 0 keeps the bare id.

`max_request_body_mb` (top level, default 256, at most 1048576 = 1 TiB) caps one request body; a stanza
may override it. Over the cap the client gets `413` before any model is loaded.
JSON and form bodies are read into memory (the filters rewrite them). A
multipart body is read only as far as its `model` field and the rest is
streamed to the backend; when the `model` part comes after a file part the body
is spooled to a temp file (deleted when the request ends) instead of RAM. A
`?model=` query skips that spool, so it wins over a `model` part past the
first 64 KB. A
media response (`audio/*`, `video/*`, `application/octet-stream`) is flushed per
chunk and never captured as text; its Activity row keeps the content type,
byte count and a body hash prefix (see Operator UI for the speech player).

`path_rewrite` (stanza only) sends a request to the backend's own route:
`[{from: /v1/audio/speech, to: /tts}]` maps a path starting with `from` to `to`
plus the rest of the path. The first matching `from` wins, so
`/v1/audio/speech/batch` needs its own entry before the shorter one if it
should not become `/tts/batch`. Both sides must start with `/`. Matching,
Activity rows and metrics keep the client's path; only the proxied request
changes.

`clone_mode` (a speech stanza only) is the reference shape the router uses for
a library voice: `ref_audio` (the default) sends a `data:audio/wav;base64,...`
URI plus `ref_text`, and `speaker_ref_b64` sends raw base64 plus `lang`. An
unknown value, or `clone_mode` on another api_type, is a load error. See Voice
library under Speech.

`decision_style` (a decision stanza only) is the wire contract the backend
speaks. `systemone` (the default, and the only value) is the System One API
passed through unchanged. An unknown value, or `decision_style` on another
api_type, is a load error that names the stanza. See Decision models.

Before a request goes to a peer, its model field (the peer's `body_field`) is
set to the peer's id in JSON, urlencoded and multipart bodies, and so is a
`model` query param on any method, so a `peer/model` id or an alias reaches the
peer as an id it serves. A multipart body that a filter or this rewrite touches
keeps its boundary and is streamed part by part, never buffered, so it goes out
chunked (no `Content-Length`). If such a body turns out not to be valid
multipart partway through (a bad part header, no closing boundary), the client
gets 400, not a 502.

## Request flow

1. The client hits this node's HTTP API.
2. The matcher reads the body (JSON and form bodies in full, up to
   `max_request_body_mb`; a multipart body only as far as its `model` field),
   then the URL.
   - JSON: the first configured body field that is a non-empty string
     (`model`, plus any stanza `body_field`).
   - Form and multipart: the `model` field, then the query.
   - GET: query `model`.
   - If that id is a local stanza, an alias, `peer/model`, or a bare
     id some peer lists, it wins over path matching.
   - Otherwise `path_prefix`: the `path_default` stanza for that prefix, or
     the first stanza in config order.
   - Otherwise the path's `api_type` (table above): its `path_default` stanza,
     or its only one. Several candidates and no default is `400` naming them.
   - Anything else is `404` with `no model id could be identified`.
3. Resolve the id:
   - Local stanza or alias → this node.
   - `peer/model` → that peer, if its configured `models` list or the
     `catalog` in its cached telemetry contains the id.
   - Bare id that only a peer lists → mesh pick (below).
4. **Local.** If the request arrived from another router
   (`X-Model-Router-Peer`), it stays here. No spill back. A stanza with
   `share: false` answers such a request (and a peer's `POST /_router/load`
   or `/upstream/{model_id}`) with `404 model not shared`, whether it is named
   by id or alias. A router on 2252e2b or earlier does not send
   `X-Model-Router-Peer` on its `POST /_router/load`, so that load counts as
   a local client's and loads the model (possibly evicting another); only
   its proxied request after that gets `404`. Upgrade every caller, or drop
   the model from their `peers[].models`, before setting `share: false`.
   - If this node cannot serve it now, try a spill first: a peer that lists the
     same `model_id`.
   - Prefer a running instance with a free slot, then a starting one. If
     every copy is at its slot cap, start another copy only when
     `max_instances` allows and a GPU fits that copy without evicting
     anything. Otherwise slot-spill to a peer that has a free slot or can
     admit a fresh load. If nothing can take it, queue on the least-loaded
     local instance. A `transcription` stanza instead waits in the router
     for a free slot (see Transcription).
   - While the model cannot be placed here (for example pinned models hold
     every card it may use), the spill is retried every few seconds. A model
     that can never fit because pinned models hold the room fails at once.
     `admit_timeout_seconds` (top level, default 60) caps the wait for local
     room; when it runs out the client gets `503` with `Retry-After`. The
     journal's mesh stream says why no peer was chosen (cooling, stale
     telemetry, not advertising).
   - `peer_spill` (per stanza) decides when this local target may spill.
     `auto` (default) spills as soon as local room is blocked or every slot
     is busy. `on_failure` waits for local admission and the load instead,
     and walks peers only when the local start fails hard (process died,
     health timed out, start cooldown) or the admit wait runs out. `never`
     also waits, but a hard start failure is answered here with `503`
     instead of walked. A peer-qualified id and a request that arrived from
     a peer are unaffected.
   - Load if needed (admission, below), wait until `health_check` returns
     200, then stream the reverse proxy. The client connection is held for
     the generation. `X-Accel-Buffering: no`.
5. **Peer.** `kind: router`: `POST /_router/load` with `{model_id}`. That
   node runs its own admission. On success, rewrite the JSON model field to
   the peer-local id (the peer's `body_field`), set `X-Model-Router-Peer` to
   this node's name, and stream the original path to the peer. `kind: openai`:
   no load call; proxy straight to `base_url`.

   A router peer serves its configured `models` plus the `catalog` its cached
   telemetry advertises, so requests reach a router peer without a `models`
   list. `models` still covers `kind: openai` peers, router peers on older
   builds that send no catalog, and every `peer/model` pool target.
6. No local capacity and no reachable peer that lists the model → `503` with
   the reason. No silent hang.

Mesh pick walks peers in config order:

- A router peer that already has the model loaded with a free slot is used
  immediately.
- An `openai` peer that lists the model is used as soon as the walk reaches it.
- Otherwise prefer a fresh router peer that can admit a new load, then one
  that lists the model but whose card is busy (that node waits and evicts;
  the origin does not 503 just because the cached free-VRAM number looks
  tight), then a loaded peer whose slots are full.
- Router peers with stale or missing telemetry are skipped. Unknown VRAM on
  a fresh peer is still tried; that node admits for real.

A peer's cached view is only a candidate hint. Accept or reject always
happens on the node that owns the GPU, inside `POST /_router/load`.

A refused load walks on to the next router peer in that order (ADR 0003). The
walk covers a direct `peer/model` target, the mesh hop after a local model
could not start, and a slot spill. A peer that answered `Retry-After` for a
model is skipped for that model until the window ends; the origin stores the
window the peer sent and runs no doubling clock of its own. A refusal with no
`Retry-After` is forgotten. The walk stops once a peer has written response
bytes, including an error body after it accepted the load. A slot spill that
finds no router peer queues on the local model. With no local model and every
router peer refusing, the client gets `503` whose body is the last failure and
whose `Retry-After` is the smallest window any refusal sent, or absent if none
sent one. An `openai` peer is a single hop. Pools keep their configured order
and do not consult remembered windows.

`POST /_router/load` is detached from the caller's cancel. A dropped client
does not abort a spin-up that is already useful. The wait is capped at
`max(spin_up_seconds, 90s) + 8 minutes`, or until this process shuts down.
A peer load joins an instance that is already live instead of starting
another copy.

## Speech

An `api_type: speech` stanza serves text to speech. The backend choice and its
measured limits are in `docs/research/tts-backends.md`.

- **Routes.** `POST /v1/audio/speech` and `POST /v1/audio/speech/batch` go to
  the stanza named by `model`, or to the speech default (the `path_default`
  stanza, or the only one). So do `GET /v1/audio/voices`,
  `GET /v1/audio/voices/{id}`, `POST /v1/audio/voices` and
  `DELETE /v1/audio/voices/{id}`; a GET or DELETE names its model in
  `?model=`, and a POST names it in the body (a JSON `model` field, or a
  `model` part of the multipart form). That holds even on a node with a voice
  library: only a POST with no model in the query or body is a library write.
  The router does not rewrite `model` for a local stanza, so the
  backend must accept the stanza id as its model name.
- **Voice list.** A model-less `GET /v1/audio/voices` on a node with more than
  one speech stanza asks the speech default (loading it if needed) and every
  other speech stanza that is already running, and merges the lists:
  `{"object":"list","data":[{"id":"narrator","model":"tts-clone"}, ...]}`. A
  voice the backend gives as a bare string becomes `{"id": ...}`; an object
  keeps its fields and gains `model`. A stanza that fails or has no voice list
  is left out (logged); when every one fails the answer is `502`, unless a
  voice library is configured, in which case the library rows are answered
  with `200`. Listing voices never starts a second speech model. On a node
  with a voice library the library's voices are merged into the same list,
  each tagged `"source":"library"`. With one candidate and no voice library
  the backend's own answer passes through unchanged.
- **Voice library.** Setting top-level `voice_dir` makes the router own voice
  writes and single-voice reads: `POST /v1/audio/voices` with no model in the
  query or body, and `GET/DELETE /v1/audio/voices/{id}`. A POST that names a
  model in its body goes to that stanza's backend instead, `?model=` still
  goes to that stanza's backend, and a model-less `GET /v1/audio/voices`
  unions the library voices with the backend presets (see Voice list).
  The library is one `<id>.wav` clip and one `<id>.json` sidecar per
  voice, so it survives a restart and needs no database. `POST` is multipart
  with `name`, `file` (`audio_sample` is accepted too), `ref_text`, `language`
  and `consent`; every one is required, and a missing `consent` is `400`. The
  clip must be a WAV, its name must match `[a-z0-9-]{1,64}`, and
  `voice_max_mb` / `voice_max_seconds` cap it (`413` over either, `409` for an
  existing id). A POST that names a model belongs to the backend and is capped
  by `max_request_body_mb` instead, so the clip cap and its 413 apply only to a
  library write. `GET` on the collection lists the library rows alongside the
  backend presets, without audio; when every candidate backend fails the
  library rows are still answered with `200`; `GET` on one id answers its
  sidecar; `DELETE` removes both files. The sidecar holds `id`, `name`,
  `hash` (SHA-256), `created`, `consent`, `who`, `ref_text` and `language`.
- **Library voice on a speech request.** `POST /v1/audio/speech` (and
  `/batch`) with a `voice` that names a library entry has `voice` removed
  before the stanza's filters, and the reference added in the stanza's
  `clone_mode`: `ref_audio` plus `ref_text`, or `speaker_ref_b64` plus `lang`.
  `language`/`lang` is filled only when the client omitted it. A body that
  already carries `ref_audio` or `speaker_ref_b64` is left alone, and an
  unknown `voice` is forwarded as a backend voice (a stock preset, for
  example). On a peer hop the voice is resolved before the hop, so the peer
  needs no copy of it; a peer with a different `clone_mode` for the same
  voice is not translated.
- **Activity.** A voice write or delete is an `admin` row (`media.kind`), not a
  generation row; the clip itself is never kept in it.
- **Formats.** `response_format` (`mp3`, `opus`, `aac`, `flac`, `wav`, `pcm`)
  passes through, and so does the backend's `Content-Type`.
- **Streaming.** The proxy flushes every chunk. With `stream: true`, or any
  chunked answer, the first audio reaches the client while the backend is
  still synthesising. The Activity writer counts and hashes the bytes but
  never holds them back.
- **Slots.** For a speech stanza `slots` caps the syntheses in each instance's
  backend at once. A request over the cap waits at the router for a free slot,
  up to `admit_timeout_seconds` (one budget with any wait for GPU room), then
  gets `503` with `Retry-After`. Other api_types still queue on the backend.
- **Other routes.** `path_rewrite` (see Config) fits a backend that serves
  speech on its own path.

Example stanza for the 24 GB card, from `docs/research/tts-backends.md` §6.1
with the command shortened (see the research note for the real flags):

```yaml
  - model_id: tts-clone
    name: "Voice-clone speech model (24 GB card)"
    command: >
      /opt/ai/venv-tts/bin/tts-serve /opt/ai/models/tts/voice-clone-base
      --served-model-name tts-clone
      --host 127.0.0.1 --port {port}
    env: ["CUDA_DEVICE_ORDER=PCI_BUS_ID", "CUDA_VISIBLE_DEVICES=0"]
    vram_mb: 9000
    device: 0
    spin_up_seconds: 300
    api_type: speech
    capabilities: [audio_out]
    match: {path_default: true}   # model-less speech and voice requests
    health_check: /health
    idle_ttl_seconds: 900
    slots: 4                      # the backend's own batch size
    port: 5933
```

A backend that serves the API on its own route adds, for example:

```yaml
    path_rewrite: [{from: /v1/audio/speech, to: /tts}]
```

## Async jobs

Video, music and sound-effect generation runs for longer than clients and
fronting proxies hold a connection, so their backends answer a submit at once
and run the job in the background. The router speaks one job shape for this,
the OpenAI-style create, retrieve, content, delete, to clients and to
backends, on two job collections: `/v1/videos` (`api_type: video`) and
`/v1/audio/generations` (`api_type: audio_gen`). Everything below applies to
both; read `{coll}` as either path. A job id belongs to the collection it was
created in: the same id under the other collection is `404`.

An audio job is created with JSON or, to attach a reference clip, multipart.
The fields follow `docs/research/music-sfx-backends.md` §3.1: `model`,
`prompt`, `lyrics`, `instrumental`, `seconds`, `seed`, `response_format` and
file parts such as `reference_audio`. The router reads only `model` and
passes the rest to the backend. Its record is
`{id, object: "audio.generation", status, ...}`, and
`GET /v1/audio/generations/{id}/content` streams the audio with the backend's
`Content-Type`. A model-less create reaches the `audio_gen` stanza marked
`path_default`, or the only one.

A backend that already speaks the job API is proxied unchanged. A video stanza
whose backend has its own job shape sets `job.adapter`:

```yaml
job:
  adapter: openai   # default: the backend speaks /v1/videos
  adapter: sdcpp    # sd-server /sdcpp/v1/vid_gen + /sdcpp/v1/jobs/{id}
```

The adapter translates the same four calls; no backend-specific code lives
outside it. `openai` is the default for a stanza with no `job` block. The
`sdcpp` adapter maps JSON or multipart submits onto `vid_gen` fields and
statuses (`generating` → `in_progress`, `cancelled` → `failed` with an error
code), serves `result.b64_json` from `GET /v1/videos/{id}/content`, and sends
`DELETE` to the cancel route. Remix is not available through the `sdcpp`
adapter. A multipart `input_reference` becomes `init_image`; a 20 MB image
rides the normal streaming upload path. An `audio_gen` backend speaks
`/v1/audio/generations` itself, or sits behind a small adapter in its stanza
`command` (research §5.4); there is no in-router audio adapter.

- **Submit.** A `2xx` answer to `POST {coll}` whose JSON has an `id`
  records the job: id, model, the local instance or peer that took it, and the
  time. The router records it before the answer reaches the client, so a poll
  can never beat it. The submit is detached from client cancel: a client that
  drops mid-submit still leaves a job the router knows about.
- **Hold.** The job takes one occupancy slot on its instance, the same count a
  mid-proxy request takes, so the idle sweep and eviction leave the model
  alone and a competing load waits or spills. The router polls
  `GET {coll}/{id}` on the target every 2 seconds. `completed`, `failed`,
  `cancelled`, a `404`, the model being unloaded, or `job_ttl_minutes`
  (default 60) ends the hold. The idle clock starts when the job ends, so
  `idle_ttl_seconds` is the window to fetch the content. `slots` does not
  bound jobs: a second submit while one runs queues on the same instance.
- **Follow-ups.** `GET {coll}/{id}`, `GET {coll}/{id}/content` and
  `DELETE {coll}/{id}` (any path under `{coll}/{id}`) name no model.
  The router looks the id up and proxies to the recorded instance or peer. It
  never loads a model for a follow-up. An unknown id is `404` with a hint to
  submit again; a job whose model is no longer loaded is `404` too. A
  `POST {coll}/{id}/remix` makes a child job, which the router records
  and holds like a submit. Content is streamed, never buffered, so a large
  result starts reaching the client while the backend still sends it.
- **Cancel.** Closing the client connection does not stop a job. A `2xx`
  answer to `DELETE` ends the job, frees the hold and forgets the id.
- **Peers.** A job that spilled to a router peer is recorded with that peer.
  Follow-ups and the router's polls go there with `X-Model-Router-Peer`; the
  peer records the same job against its own instance and holds it.
- **Table.** In memory only, like Activity. `job_table_max` (default 256) caps
  it: a full table drops its oldest finished job. Running jobs are never
  dropped, so the table can run over the cap while every entry is running.
- **Restart.** A router restart stops every backend and forgets every job.
  A client polling an old id gets `404` and submits again.
- **Visibility.** `/_router/status` has `jobs` (running jobs per model id) and
  `/metrics` has `model_router_jobs_running{model}`. Activity logs each job
  as one `POST {coll}` row, written when it ends, with `job_id`,
  `job_state` and the duration from submit to end.

## Realtime sessions

`GET /v1/realtime` with a websocket upgrade is one long-lived session on one
instance. The router never reassembles messages. Frames, binary audio
included, are copied straight through. `docs/research/realtime-backends.md`
has the backend notes.

- **Model.** `?model=` routes like any GET. With no `model` in the URL the
  router answers the handshake itself, then waits up to 5 seconds for the
  client's first frame. If that is a text frame with `session.model` (as in
  `session.update`), the id is copied into the query and the session routes as
  if the client had sent `?model=`. The frames read so far go to the backend
  unchanged, ahead of the rest, and the backend's own `101` is dropped. With no
  model in the frame, or no frame in time, the realtime `path_default` stanza
  (or the only one) serves it. If nothing can serve it, the client gets a close
  frame instead of an HTTP status, because the `101` is already out: `1008`
  with the reason for a `4xx` (unknown model), `1011` otherwise. The router
  echoes the client's first offered subprotocol and agrees no extensions.
- **Pools** upgrade on the member they resolve to. Once the backend switches
  protocols the attempt is committed, so there is no retry on the next target.
- **Peers.** A session for a peer's model upgrades through the peer, with the
  query `model` rewritten to the peer-local id. A model read from the first
  frame is in the query by then, so it is rewritten the same way. The frame
  itself is not edited.
- **Hold.** An open session holds an occupancy slot on its instance until the
  socket closes, the same as a request mid-generation. The idle sweep and
  eviction leave the model alone, and a load that needs its VRAM waits or
  spills. The idle clock starts when the session closes.
- **Cap.** `session_max_minutes` (top level, default 0, no cap) closes a
  session that stays open longer. The client gets close code `1001`, sent
  between frames. After a second the router drops the connection to the
  backend.
- **Visibility.** `/metrics` has `model_router_realtime_sessions{model}`, the
  sessions open now. Activity logs one row per session, written when it closes
  (see Operator UI).
- **Restart.** `http.Server.Shutdown` does not wait for hijacked connections,
  so a router restart drops open sessions.

## Transcription

`api_type: transcription` serves the OpenAI `/v1/audio/transcriptions`
multipart upload. The backend chosen in `docs/research/stt-backends.md` is
whisper.cpp `whisper-server`, started on the OpenAI path, so it needs no
rewrite:

```yaml
  - model_id: whisper-large-v3-turbo
    name: "Whisper large-v3 Turbo (ggml Q5_0, STT)"
    aliases: [whisper-1, stt, transcription]
    command: >
      /opt/ai/bin/whisper-server
      --model /opt/ai/models/ggml-large-v3-turbo-q5_0.bin
      --vad-model /opt/ai/models/ggml-silero-v6.2.0.bin
      --host 127.0.0.1 --port {port}
      --request-path /v1/audio --inference-path /transcriptions
      --language auto --convert --vad --flash-attn --threads 8
    env: ["CUDA_DEVICE_ORDER=PCI_BUS_ID", "CUDA_VISIBLE_DEVICES={gpu}"]
    vram_mb: 2000
    device: 0
    spin_up_seconds: 60
    api_type: transcription
    match: {body_field: model}
    health_check: /v1/audio/health
    idle_ttl_seconds: 300
    slots: 1
```

- **Routing.** By the multipart `model` field (or `?model=`), else the
  `path_default` transcription stanza, else the only one. `peer/model` and a
  spill rewrite the multipart `model` part and stream the file part unchanged.
- **Formats.** Every `response_format` (`json`, `text`, `srt`, `vtt`,
  `verbose_json`) and `timestamp_granularities[]` passes through. `json` and
  `verbose_json` keep the backend's `application/json`. `text`, `srt` and
  `vtt` reach the client as `text/plain; charset=utf-8`, whatever type the
  backend sent (`whisper-server` answers `text/html`, `application/x-subrip`
  and `text/vtt`). A streamed (SSE or chunked) answer is flushed per chunk.
- **Translations.** This stanza serves transcriptions only: `whisper-server`
  has no translation path. Send `translate=true` on the transcription path, or
  run a second process; `docs/research/stt-backends.md` explains both.
- **Slots.** A transcription backend runs one upload at a time and holds each
  upload it accepts in memory, so the router never sends a stanza more than
  `slots` uploads at once. The rest wait in the router, unread, for up to
  `admit_timeout_seconds`, then get `503` with `Retry-After`. Other types still
  queue on the backend.
- **Long audio.** The router sets no timeout on a proxied request. A stanza's
  `request_timeout_seconds` (default none) cuts its requests off with `504`
  after that long; the load before it does not count.
- **Other paths.** `path_rewrite` (any stanza) is a list of `{from, to}`; the
  first `from` that prefixes the request path is replaced by `to` on the way to
  a local instance. Activity and metrics keep the client's path. A peer gets
  the client's path and applies its own rewrite.

## Decision models

`api_type: decision` serves a prefill-only decision model: a state and named,
typed questions in, a probability per option out, no generated text. The
contract is the System One API, `POST /v1/systemone`, passed through unchanged
([ADR 0004](docs/adr/0004-decision-models-pass-system-one-through.md)).
The buster RTX 3090 smoke test confirmed `llama.cpp-olala` (`55c22dc`) serves
Kev-9B on that route from a GGUF, while `/opt/ai/bin/llama-server`
(`llama.cpp-unified`, `10881`) lacks `/v1/systemone` (d1-Omni-2B remains
untested on GPU); the
candidates and their licences are in
[docs/research/decision-models.md](docs/research/decision-models.md).
`configs/kev-9b.example.yaml` is the example stanza.

- **Routing.** By the JSON `model` field (id or alias), else the
  `path_default` decision stanza, else the only one. `peer/model`, slot spill
  and peer spill work as for any stanza. A peer hop sets the body's `model`
  field, which re-encodes the JSON as on every peer hop: key order and
  escaping can change and numbers pass through float64. Through a pool, a
  `5xx` from one target (the malformed-reply `502` included) moves on to the
  next target, as for any pool, and the last failure is a `503`.
- **Request check.** On every route (stanza, alias, path default, pool,
  `peer/model` or mesh id), `POST /v1/systemone` must be
  `application/json`, a JSON object with a `state` and a non-empty
  `questions` object whose entries each carry a `type`. Anything else is a
  `400` naming the model and the fault, sent before any model is loaded here
  or on a peer. The values (`choice`, `score`, `noul`, options, rubrics) are
  the backend's to judge. On a local stanza the body reaches the backend byte
  for byte.
- **Reply check.** A `2xx` reply must be a JSON object with an `answers`
  object (up to 1 MB); anything else is a `502` naming the model. The router
  drops the client's `Accept-Encoding` so a gzipped reply arrives decoded; a
  reply in any other `Content-Encoding` passes through unchecked. A good reply
  reaches the client byte for byte, so `probabilities`, `confidence`, `noul`,
  `usage` and any latency field the backend adds survive unchanged. Any other
  status, `402` and `403` included, reaches the client once: no retry and no
  peer walk (a pool's `5xx` aside, see Routing). The reply check runs on the
  node that serves the stanza.
- **Other routes.** `/v1/systemone/permute` and `/v1/systemone/separate` route
  to the decision stanza but are not checked.
- **Activity.** A `2xx` `/v1/systemone` row carries `decision`: `questions`
  (the count sent), `outcome` (`name=answer` per answer, by name, the value as
  the model wrote it) and `confidence` (the lowest any answer reported, absent
  when none did). The row keeps its token stats. Bodies are captured like any
  other JSON row.

## Placement

`device` says which GPUs a stanza may use:

| Value | Meaning |
|-------|---------|
| empty | Any GPU on the node. One card per instance. |
| `"1"` or `"CUDA1"` | That card only. |
| `"1\|2"` | One of the listed cards, chosen per load. Command or env must contain `{gpu}`. |
| `"0,1,2"` | One process across every listed card. No `{gpu}`. `max_instances` must be 1. |
| `"cpu"` | No card at all (a CPU speech or transcription backend). Usually with `vram_mb: 0`. |

Single-card ranking, best first: a card that is not already running another
copy of this model, then the tightest fit (leftover VRAM in 1 GB buckets, so
nvidia-smi noise does not override device order), then the order written in
`device`.

A split stanza's `vram_mb` is divided across the listed cards in proportion
to each card's available VRAM, so a resident on one card keeps its bytes and
the emptier cards take a larger share. The backend does its own tensor split
(llama.cpp `--fit`, for example). The router only reserves the shares.

`vram_mb` is the admission budget, not a live measurement. Actual nvidia-smi
use can be lower. Fit is the tighter of ledger free (`total - reservations`)
and live free (`nvidia-smi` free, plus credit for reservations just released
whose free-memory reading has not caught up).

## Admission control

Every node is the sole authority over its own GPU state. Other nodes hold a
cached, possibly stale copy and never treat it as ground truth.

- The reservation ledger is local and serialized.
- `load` reserves before spawn and keeps the reservation until unload or a
  failed start, so a crash-restart does not have to reserve again and two
  concurrent loads cannot double-book the same free bytes.
- A child that dies or never goes healthy gets one retry. That retry does
  not evict neighbours: the failure was this model.
- If the ledger cannot reserve and the caller is allowed to wait, eviction
  runs (below), then the load waits until a reservation frees or the wait
  is cancelled.
- A model is unschedulable only when every candidate card is known and
  smaller than `vram_mb` (for a split, when some card is smaller than its
  share). Missing telemetry waits. An occupied card that is large enough
  waits or evicts.
- An extra copy never evicts and never waits for VRAM. If its card is gone,
  the request queues on a sibling that is already up.
- `headroom_mb` is subtracted once from each GPU's available VRAM (the
  tighter of live and ledger free) before any `vram_mb` check. A split
  model's share is checked against each card after that card's headroom.
  It does not change a stanza's `vram_mb` and is not a reservation.
- `vram_mb <= 0` with no GPU telemetry is allowed (a CPU process). A positive
  `vram_mb` is refused until the first successful poll.
- A `device: cpu` stanza never touches the ledger: `Reserve` returns no GPU
  index, so it is never admitted against a card and never evicts to fit. See
  CPU-only placement in the Placement section above.

## Eviction

Something that is mid-request, holding a running async job, still starting,
or already stopping is never unloaded. A stanza with `vram_mb <= 0` is never unloaded to make room; it
does not free a GPU. `hold_seconds` (default 0) also skips eviction for that
many seconds after the instance first reports healthy, so a long cold start
is not reclaimed before a client can reach it. The idle sweep skips a hold
the same way.

Two mechanisms:

- **Idle sweep.** Every 30 seconds, each instance with `idle_ttl_seconds > 0`
  that has had no request for that long is unloaded. `idle_ttl_seconds: 0`
  is resident and is never swept. Each copy ages on its own, so an idle extra
  copy can go while a busy sibling stays. The sweep exists so VRAM returns
  to the machine even when no new load is waiting.
- **Make room for a load.** Stale non-residents first, then other idle
  non-residents, then residents (`ttl <= 0`), and only when they are not
  mid-request. For a single-GPU model the router plans every candidate card
  and runs only the gentlest plan: lowest eviction kind, then fewest MB,
  then device order. A split model walks every listed card until each share
  fits.

**Preload restore.** A model listed in `preload` that was evicted to make
room comes back on its own. The node remembers the eviction (stale, idle or
resident) with the instance that caused it, and when a model stops (the
idle sweep, or `POST /_router/unload`) the node starts the preload models again in
config order. A restore runs only when the model fits without evicting
anything (`CanAdmit`) and is not already starting, so it never evicts to
bring a preload back and never competes with a load in flight; a model that
still has no room keeps its mark and is retried on a later free. A preload
the operator unloaded itself, or one a reload dropped from `preload`, stays
down. Each restore logs `restoring preload <id> after eviction by <id>`.

## Supervisor

One supervised process per instance, on that instance's port. Health is
polled until `spin_up_seconds`. While the backend is still loading, a health
body with a numeric `progress` that differs from the last one moves the
deadline to now plus `spin_up_seconds`; there is no second cap. The same
number again, or no number, expires on the deadline already set. A 200
response ends the wait whatever the body says. The process must still be alive when health
passes, so a leftover occupant of the port cannot be mistaken for this
spawn. The process is not bound to the HTTP request that triggered it.

**Load progress in the stream.** `stream_load_progress: true` (top level,
default `false`) makes a held `stream: true` `POST /v1/chat/completions` to a
local backend show life while the model starts. Each second the router writes
an SSE chunk (`role: assistant`, `reasoning_content: "loading model… 42%"`)
whenever the text changes; the percentage is the last health `progress`
(read as a 0-1 fraction). Once the backend is healthy the real stream follows
on the same response. If the start fails after the first chunk, the client gets
a `data: {"error": ...}` event and `data: [DONE]`, and the router does not try
a spill target, because the `200` is already sent. A load that finishes before
the first tick writes nothing. Non-streaming requests and every other route are
unchanged: the connection is held and the body stays empty until the response.

An unexpected exit while the model is supposed to be running restarts it
with backoff from 1 second, doubling to 30 seconds, until unload or
shutdown. Stop is SIGTERM to the process group, then SIGKILL. On Windows the
stop path is process-kill only.

A model that never becomes healthy is a different event from one that crashes
after it was healthy (ADR 0001). After the one retry inside a start, the
failed start opens a **start cooldown** for that model on this node: 10
seconds, doubling on each consecutive failed start up to 5 minutes. A start
that becomes healthy resets the next window to 10 seconds. The windows are
fixed, not config. Every copy of the model shares the window.

- A request inside the window gets `503` with `Retry-After` set to the whole
  seconds left. It spawns nothing and evicts nothing.
- `POST /_router/load` from a peer gets the same `503` and `Retry-After`, and
  this node does not call another node. A request proxied from a peer is
  refused here and not sent onward.
- Other models on the node start normally, and a generation already in
  flight keeps running.
- A crash restart does not open or wait on a start cooldown.

Extra-instance ports are allocated above every stanza port and every
`reserved_ports` entry, in config order. `-check` prints them.

## LAN discovery

`discovery` adds router peers the config does not name. On startup, then on a
backoff timer, the router probes `GET /_router/telemetry` on every address in
each scanned subnet across `ports`. The first scan runs at once; the gap starts
at `interval_seconds` (30), doubles after each scan with no change, and caps at
`max_interval_seconds` (600, or `interval_seconds` when that is larger). A peer
added or dropped resets the gap to `interval_seconds`.

- With `subnets` empty the scan covers each private IPv4 `/24` on an up,
  non-loopback interface. RFC1918 ranges only. `exclude` drops CIDRs or bare
  IPs. Prefixes wider than `/16` are skipped.
- Probes run 32 at a time with a 500 ms timeout per address.
- The telemetry `node` field identifies a peer; this node skips itself.
  Several addresses for one node collapse to one peer: a configured entry
  wins, otherwise a non-proxied response wins, then the earliest port in
  `ports`. A proxy usually adds no response header, so the port order is the
  evidence when the proxied flag ties: `ports` lists the direct router port
  first.
- A discovered peer is `kind: router`, named by node, and advertises the
  catalog its telemetry reports (the model ids it reports loaded when a peer
  sends no catalog). Configured entries win on every field.
  A discovered peer missing from 3 consecutive scans is dropped; configured
  peers are never dropped.
- `enabled: false` (or an absent scan) makes no connections. Use it on
  isolated nodes and in tests.

## Telemetry

Local poll default 2 seconds. Peer sync is a pull of `GET /_router/telemetry`
every 5 seconds. Cached telemetry older than 15 seconds is unknown, and that
router peer is left out of candidate selection. `kind: openai` peers are not
polled.

The snapshot a node publishes:

- Per GPU: index, name, total MB, free MB, free MB if stale models were
  evicted, free MB if idle models were evicted. All three free figures are
  after `headroom_mb`.
- Per configured stanza that declares an `image_pipeline`: the advertised
  `caption` format under `models`, keyed by `model_id` (an empty object means a
  pipeline with no caption step). It is advertised whether or not the model is
  loaded, so an idle-evicted copy still reports how it would serve a request.
  The field is absent when no stanza has a pipeline, so older peers parse the
  snapshot.
- `catalog`: every local stanza `model_id` and filter-set alias this node
  shares, so a peer knows what to ask it for without listing it in config.
  A stanza with `share: false` is left out of `catalog`, `models` and the
  running instances below, and its requests out of `in_progress` and
  `recent`. Peer model advertisement reuses this existing
  string list rather than adding a `models` array of objects, because
  `models` already carries the image-pipeline map above and older peers parse
  it as that map. So an advertised peer model carries only its id: its catalog
  family, owner and parameter count come from the shared metadata file, and it
  shows no `api_type`, capabilities or VRAM size.
- Each running instance: `model_id`, instance key when it is not instance 0,
  `fresh` or `stale`, VRAM budget, GPU, slot count and in-flight count. A
  `device: cpu` instance has no GPU entry (`gpu: none`).
- `in_progress`: up to 50 logged requests still running (the rows the
  Activity log will write), newest first: `id` (the Activity id the row will
  get), `model`, `target`, `method`, `path`, `started`, `from_peer` (the
  incoming `X-Model-Router-Peer`), `origin`, `ttft_ms` and streamed `tokens`
  once the first token is out, and the first 120 characters of the prompt. No
  bodies.
- `recent`: the last 20 finished Activity rows as summaries (`id`, `model`,
  `path`, `status`, `duration_ms`, `tokens`, `target`, `from_peer`,
  `origin`), so a peer can see a request it saw running finish.

`origin` is who sent the request: `local` for a client of the node, else the
peer in `from_peer`. Every Activity row, running entry and stream row carries
it. `target` is not the origin: it names the node that served the request,
which is this node for a request a peer forwarded in. A stream row from a
peer's telemetry gets that peer's name (or its `from_peer`), since the peer's
own `local` means a client of the peer. The Activity page's peer filter
matches on `origin`: Local is `local`, and the peer list is the configured
peers plus every origin in the rows, so a sender that is not a configured
peer can still be picked.

Node name plus `id` keys a request across the mesh. Both lists are left out
when empty, and older telemetry without them still parses. Rows whose model
is a `share: false` stanza (by id, alias or filter-set id) are left out of
both; the local `GET /_router/activity` still lists them.

Candidate selection treats a card as empty enough to try when idle-evicted
free is within 2 GB of the card total. nvidia-smi never reports a fully idle
card. A peer that lists the model still fits when its card is empty even if
this node's own `vram_mb` is larger than that card: the hint is local, and
the peer admits against its own budget.

When the local stanza's `image_pipeline.caption` is set, peers whose copy
advertises the same caption are ranked first. A peer that advertises no
caption (or an older peer that does not report the field) is only a fallback,
tried when no matching peer can take the request; the default `auto` spill
policy allows that fallback. The mesh log marks such a fallback:
`peer walk ideogram4 -> plain (fallback: no ideogram4 caption)`. The no-peer
line lists each peer's skip reason (`cooling`, `telemetry stale`,
`refused`) without a caption hint.

## HTTP API

| Path | Purpose |
|------|---------|
| `/v1/*`, `/v/*`, `/sdapi/v1/*`, `/rerank`, `/reranking`, `/infill`, `/completion`, `/props`, `/slots`, `/tokenize`, `/detokenize`, `/apply-template` | Passthrough to the resolved backend. `/` is the same when a model id is present. |
| `/v1/models` | One row per mesh `model_id`: every local stanza, plus models listed by fresh router peers and by openai peers. No aliases, no pools, no `peer/model` ids. Rows carry deployment metadata (`context_length`, `max_completion_tokens`, `architecture`, `supported_parameters`, `default_parameters`, ...); see Model metadata. |
| `POST /_router/load`, `POST /_router/unload` | This node's admission. Body `{"model_id":"..."}`. Unload of a model id stops every instance. A load of a paused model is `503` with `Retry-After`. |
| `POST /_router/pause`, `POST /_router/pause/{model_id}`, `POST /_router/resume`, `POST /_router/resume/{model_id}` | Operator pause for the node or one model (id or alias; unknown: 404). See Pause. |
| `GET`, `DELETE /v1/videos/{id}` and `/v1/audio/generations/{id}`, `GET .../{id}/content` | Async job follow-ups, routed by job id to the instance or peer that owns the job. Unknown id: 404. See Async jobs. |
| `GET /_router/status` | Node name, catalog, local telemetry, cached peers, running async jobs per model (`jobs`), and what is paused (`paused`: `{"node":bool,"models":[...]}`). |
| `GET /_router/telemetry` | The snapshot peers pull. |
| `GET /_router/logs` | Router, upstream, and mesh rings, plus a scrape of each running backend's `/metrics`. |
| `GET /_router/logs/{model_id}` | One model's log ring as JSON (`lines`), for the UI's polling fallback when a proxy holds the live stream open (ids may contain slashes). Unknown id: 404. |
| `GET /logs` | Recent combined log as `text/plain`; `Accept: text/html` redirects to `/ui/`. |
| `GET /logs/stream`, `/logs/stream/proxy`, `/logs/stream/upstream`, `/logs/stream/mesh` | Live plain-text stream: combined, router-only, all backend output, mesh. History first unless `?no-history`. |
| `GET /logs/stream/{model_id}` | One model's backend output (ids may contain slashes). Unknown id: 404. A model named `proxy`, `upstream` or `mesh` is shadowed by the filter paths. |
| `GET /_router/activity/stream` | Server-sent events: `snapshot` on connect (same JSON as `GET /_router/activity`), then `done` (one row, same JSON as a list element) each time a row is recorded. `progress` (`{"in_progress":[...]}`) lists the requests running here and on fresh router peers, checked every second and sent when the list changes; a peer entry carries `node` (the peer name). The peer's half of a request forwarded between it and this node is left out, since the local row shows it, and so is an entry whose `from_peer` is another fresh peer, since that sender's row shows it. The snapshot holds local rows only; the page keeps the peer rows it already has. When a peer entry leaves the list and its id is in that peer's telemetry `recent`, a `done` follows built from that summary, with `node` and `peer_url`; one from a stale peer just drops out. A subscriber more than 32 rows behind is disconnected and reconnects for a fresh snapshot; it never holds up recording. `X-Accel-Buffering: no`. |
| `GET /_router/activity/series?hours=` | Hourly totals per model for the Activity charts, from every stored row (not only the 200 in memory): `requests`, `errors`, `prompt_tokens`, `completion_tokens`, and `queue_ms` / `prefill_ms` / `decode_ms` summed over the `timed` requests that reported upstream timings. `hours` 1 to 336, default 24. |
| `DELETE /_router/activity/{id}` | Forgets one row's capture (bodies, thumbnail, audio) in memory and in the store; the row stays. 404 when it has none. |
| `GET /_router/activity`, `GET /_router/activity/{id}`, `GET /_router/activity/{id}/thumb`, `GET /_router/activity/{id}/audio`, `GET /_router/activity/{id}/image/{side}/{n}` | In-memory generation log (`entries`, plus the requests still running as `in_progress`, as in telemetry), request/response captures, and the image thumbnail or speech audio kept for the row (404 when nothing was kept). `image/{side}/{n}` is a preview (JPEG, long edge 1024 px) of base64 image `n` in the request (`side` = `req`) or response (`resp`), numbered as the capture's `[image n: …]` placeholders; previews count towards the 8 MB capture budget and are dropped first when it is full. |
| `GET /upstream/{model_id}/...` | Strip the prefix and proxy to that local backend. |
| `GET /ui/` | Embedded operator UI. |
| `GET /health` | `OK`. |
| `GET /metrics` | Prometheus: up, running models, running async jobs per model, GPU free and reclaimable, peer freshness, requests, latency, tokens by kind (`prompt` includes cache hits, `cached`, `completion`), and prefill/decode phase tokens and seconds (`model_router_phase_tokens_total` / `model_router_phase_seconds_total{phase="prefill"|"decode"}`; tokens ÷ seconds is pp or tg speed). |

### Variants

A stanza may list `variants`: smaller launches of the same model, such as a
lower quant or a shorter context, largest first. Each has a `command` and a
`vram_mb` smaller than the launch before it, and may set `name`, `env` and
`context_length`; anything else (id, port, device, routing, TTL) is the
stanza's.

When the model is stopped and a request needs it, the router picks a launch:

1. The full stanza, if it fits now or once stale models are evicted.
2. Otherwise the largest variant that fits now without evicting anything.
3. Otherwise the full stanza, through the usual eviction and admit wait.

So a smaller variant beats unloading an idle model, a stale model is still the
first thing given up, and a busy model is never touched. A request is not
spilled to a peer while a variant fits here.

A running variant is not swapped up when room frees; it runs until it idles
out or is unloaded, and the next start picks again. `/_router/status` shows
`variant` and its `vram_mb`; `/v1/models` `context_length` is the running
variant's (its `context_length`, else `--ctx-size` in its command), and the
full stanza's while stopped. A config reload keeps a running variant when the
variant of that name still has the same launch. `variants` cannot be combined
with `max_instances` above 1.

### Pause

An operator can stop new work on the whole node or on one model without
editing the config. A pause applies to the next request; requests already
running always finish.

- A client request for a paused model goes to a peer that has the model (the
  usual peer walk). When no peer takes it, the client gets `503` with
  `Retry-After: 60`. A request that came from a peer is not walked on; it
  gets the `503`.
- A peer's `POST /_router/load` for a paused model is `503` with `Retry-After`,
  so the mesh cannot route around a pause.
- Telemetry carries `node_paused` and `paused` (shared models only). Peers
  leave a paused node or model out of their walk.
- `?unload=true` on a pause unloads each affected model once its last running
  request ends. Without it, a paused model stays loaded (default).
- A resume of one model does not lift a node pause, and the other way round.
- `pause_state_file` (top level, optional) keeps the state across restarts:
  written atomically on every change and read at start-up. An unreadable file
  is logged and the node starts unpaused. Without it, pauses live in memory
  only. A config reload never changes the pause state.
- `/metrics`: `model_router_paused{node,model}` (`model=""` for the node).
- The dashboard has a Pause node / Resume node toggle and a Pause / Resume
  button on each local model row; a paused row shows `paused`.

### Peer model discovery

An `openai` peer with `discover_models: true` has its model list fetched at
start-up and every `peer_discover_seconds` (default 3600). The list URL is the
base URL plus `/models` when the base has a path (`https://openrouter.ai/api/v1`
lists `/api/v1/models`), else `/v1/models`. The call sends the peer's own key
(`api_key_env`) and no client credential.

- Only ids matching an `include` glob and no `exclude` glob are added.
  `include` is required, so a hosted catalogue of hundreds of models is never
  added by accident; `["*"]` takes everything. In a glob `*` matches any run
  of characters including `/`, `?` one character.
- The ids are added to the peer's static `models`, route like them and show
  on `/v1/models` as remote rows, with `context_length` and
  `max_completion_tokens` when the upstream reports them (`top_provider`,
  `context_length` or `max_model_len`).
- A failed fetch keeps the last good list. The mesh log notes the failure once
  and the recovery once, not every round.
- `discover_models` on a `router` peer is a config error: router peers already
  list their models in telemetry.

### Model metadata

Each `/v1/models` row keeps `id`, `object`, `created`, `owned_by`, `name`,
`capabilities`, `status` and `meta`, and adds the deployment facts proxies and
coding agents read, in OpenRouter's field names. Every field is optional: it is
omitted when unknown, never guessed, and standard OpenAI clients ignore it.

| Field | Source |
|---|---|
| `context_length` | The stanza's `context_length`; else what the running backend reported (`/props` `default_generation_settings.n_ctx`, then `/v1/models` `meta.n_ctx` or `max_model_len`); else `--ctx-size` / `-c` in the command, read after any `taskset`, `numactl`, `nice` or `env` wrapper. A hub's lab limit is never used. Text, embedding and rerank models only. |
| `max_completion_tokens` | The stanza's `max_completion_tokens`. |
| `top_provider` | `context_length` and `max_completion_tokens` again, in OpenRouter's nested form. |
| `architecture.input_modalities` / `output_modalities` | From `api_type` and `capabilities`: a chat model takes `text` plus `image` (`vision`), `audio` (`audio_in`) and `video` (`video_in`), and gives `text` plus `audio` (`audio_out`). |
| `thinking_levels` | The stanza's `thinking_levels`. |
| `supported_parameters` | The stanza's list; else, for a text model, `max_tokens`, `temperature`, `top_p`, `stop`, each `sampling_defaults` key, `tools` / `tool_choice` with `tools`, `reasoning` / `include_reasoning` with `reasoning` or thinking levels, and `reasoning_effort` with thinking levels. |
| `default_parameters` | The stanza's sampling defaults, after `generation_config` seeding. |
| `meta.modelrouter.hf_repo` | The row's Hugging Face repo, for optional enrichment from a registry. Never a source of deployed limits. |

The backend is asked for its context only when the config does not give it,
once per backend start, when `/v1/models` or `/_router/status` is read; a load
sends the backend no extra request. The value is tied to the launch command, so
a reload that changes the command drops it. A remote row carries the metadata
its peer advertises in telemetry (`model_meta`).

**Sampling defaults.** `sampling_defaults` maps a request field to a number.
Keys: `temperature`, `top_p`, `top_k`, `min_p`, `typical_p`,
`presence_penalty`, `frequency_penalty`, `repetition_penalty`,
`repeat_penalty`. On a `POST` to a generation route (`/v1/chat/completions`,
`/chat/completions`, `/v1/completions`, `/completions`, `/completion`,
`/v1/messages`, `/v1/responses`) with a JSON object body, each default is set
only when the body has no such key. A key the client sent, even as `null`,
is never changed. The rest of the body is passed on byte for byte: the new
keys are added after the opening brace. Any other route, a body that is not a
JSON object, or one over 32 MB goes through unchanged. With no defaults the
router does not touch the body (off unless configured).

`thinking_sampling_defaults` overrides `sampling_defaults` for a request that
asks for one of the stanza's `thinking_levels`, as `reasoning_effort` or
`reasoning.effort`; still only where the client was silent. Each level must
be listed in `thinking_levels`.

`generation_config` names a Hugging Face `generation_config.json`, read when
the config loads (a missing or broken file fails the load). Its `temperature`,
`top_p`, `top_k`, `min_p`, `typical_p` and `repetition_penalty` fill the
`sampling_defaults` keys the stanza leaves out. A file with `do_sample: false`
describes greedy decoding and fills nothing.

Defaults apply on the node that serves the request, from that node's stanza,
so a request spilled to a peer gets the peer's defaults.

`api_type` and `capabilities` are published in `/v1/models` and
`/_router/status` (each catalog row carries `api_type` and `capabilities`), and
the UI uses them to pick which models the Playground tabs offer and which mic
and camera controls the Chat tab shows. A local speech row also carries
`clone_mode`, so the Playground shapes a one-off voice clone the way the
backend takes it. `api_type` also
gives a model-less request its default route (see the api_type table in the
Config section). A request that names a model, or a stanza's explicit
`match.path_prefix`, still wins over that fallback.

### Activity store

`activity.store` (off by default) writes each finished Activity row, with its
capture, thumbnail and audio when it has them, to an append-only JSON-lines
file (mode 0600). No database. On start-up the file is read back: the newest
200 rows and their captures (within the 8 MB budget) fill the Activity page,
ids continue after the last stored one, and every stored row counts towards
the charts. Image previews are not stored.

The live file rotates to `path.1`, `path.2` ... at an eighth of `max_mb`;
rotated files are dropped oldest first while the total is over `max_mb`
(default 500) or once they are older than `max_age_days` (default 14), and
older rows are not restored. A line cut short by a crash is skipped. A store
that cannot be opened is logged and Activity stays in memory; a write error
is logged once and never fails a request. The store is opened at start-up;
a config reload does not move it.

`activity.no_capture` names callers whose bodies are never kept, in memory,
on disk or in exported trace content: a request presenting a key from
`key_envs` (each an environment variable holding one key, read when the
config loads; unset is a config error), from an address in `sources`, or
proxied here by a node in `peers`. Its row keeps timing and token counts,
with `no_capture: true`, and no prompt preview, transcript or answer. When
such a request is spilled to a peer the router adds
`X-Model-Router-No-Capture: 1`, and the peer keeps no bodies either. A peer
believes that header only on a request that also carries
`X-Model-Router-Peer`, and the router strips any client copy before
forwarding.

The Activity page draws hourly tokens, requests and errors for the last 24
hours, mean queue, prefill and decode time per model (queue is time to first
token less prefill), and a per-model table, from
`/_router/activity/series`. A capture can be deleted from its dialog.

## Operator UI

`/ui/` is HTML, CSS, and script embedded in the binary. Catalog Load and
Unload start and stop this node's stanzas only. Choosing a remote `model_id`
in the Playground is an ordinary `/v1/...` request, so this node
spills or proxies. Activity keeps the last 200 proxied requests, with at
most 256 KB per body and 8 MB of captures, in memory, and with
`activity.store` also on disk (see Activity store). A JSON body (up to
8 MB buffered, 32 MB for an image response) or SSE stream over 256 KB is
clipped inside so it still parses: the longest strings are cut to a common
length with a `…[clipped 1.4 MB]` marker, base64 images become
`[image 0: png 1.3 MB]`, and a long stream keeps its first and last events
with the middle summarised as one SSE comment. The capture's `clipped_fields`
names each clipped path (`request.messages[3].content`, `response.images[0]`,
`response.events[40:2800]`); `truncated` is set only when a body was cut as
raw bytes (not JSON, or over the buffer). An image response
also keeps a downscaled thumbnail (160 px long edge, JPEG) in that budget. A
media response (`audio/*`, `video/*`, `application/octet-stream`) is not
captured as text; its row keeps the content type, byte count and a body hash
prefix, and a generation response of at most 256 KB is kept whole in the
budget for the speech player. Audio, video, realtime and voice library rows
carry a `media` summary instead of token stats: speech (characters, voice,
length from the WAV header), transcription (file name, upload bytes, output
characters, language, first 200 characters), video and audio_gen jobs (job
id, state, length; the submit response only), realtime (one row per session,
written when the websocket closes, with frames each way and the close code),
and `admin` for `POST /v1/audio/voices` and `DELETE /v1/audio/voices/{id}`.
`/metrics` adds `model_router_media_requests_total` and
`model_router_media_seconds_total` per `api_type`. A decision row carries a
`decision` summary next to its token stats (see Decision models).
It resets on restart. Authorization and cookie headers are not stored.

**Themes and saved settings (#254).** A Theme control in the top bar offers
Green, Light and Dark. Green is the retro phosphor look with effects (FX).
Light and Dark are plain themes after the GOV.UK Design System: one
sans-serif face at 16px, sentence case, underlined links, flat controls, a
yellow and black focus ring, 1px borders, no animation, and every text and
control colour at WCAG 2.2 AA contrast or better. In Light and Dark the FX
toggle is hidden and the pixel field is stopped.

With no saved choice the UI follows the computer's light or dark setting;
Green is only ever picked by hand. A small script in `<head>` applies the
theme before the page draws, so there is no flash of the wrong theme. The
browser keeps two settings and nothing else, in `localStorage`:
`model-router.theme` (`green`, `light` or `dark`) and `model-router.fx`
(`on` or `off`, saved by the FX button, the `x` key and the `fx` command).
With no saved FX value, FX is on unless the computer asks for reduced
motion, more contrast or forced colours; a saved value wins over that.
Choosing Light or Dark leaves the saved FX value alone, so Green gets it
back. If browser storage is blocked, the UI still works and just doesn't
remember.

**Catalog metadata.** Catalog rows are filled from the model's own repo on
Hugging Face, with ModelScope as the alternative, when `catalog.hub` is on
(it is off by default, which makes no hub request). Each row's repo is the
stanza's `hf_repo:` / `modelscope_repo:`, else the metadata file's `hf_repo`,
else one read from the command line only where it is clear: a llama.cpp
`--hf-repo` / `-hfr` value, a path in a Hugging Face cache
(`.../models--<owner>--<name>/snapshots/...`), or a `--model <owner>/<name>`
value. A bare GGUF file name maps to no repo. With `modelscope_fallback: true`
a Hugging Face id is also tried on ModelScope.

- Hugging Face: `GET {hf_base}/api/models/{repo}` gives `author` (owner),
  `pipeline_tag` (modality), `cardData.license` (licence), `safetensors.total`
  or `gguf.total` (params, shown as `27B` / `0.6B`) and `gguf.context_length`.
  A repo with no parameter count looks up its `cardData.base_model` once. The
  owner's avatar (`/api/organizations/{author}/avatar`, then
  `/api/users/{author}/avatar`) is the row's icon when its family has none.
  The token in the env var named by `hub_token_env` is sent as a Bearer token
  to Hugging Face only.
- ModelScope: `GET {modelscope_base}/api/v1/models/{owner}/{name}`, reading
  owner, licence, task and parameter count from `Data`. Used when
  `hub: modelscope`, or with `hub: both` when the Hugging Face lookup fails
  or answers 404 and a ModelScope id is known.

The router looks up each distinct repo in the background after startup
(startup never waits), one request at a time with a short pause, a 15 s
timeout and a 1 MB body cap, then again after `hub_refresh_seconds`. A
failed lookup, a body over 1 MB or invalid JSON keeps the last good copy,
logs one warning per repo for the run of failures and retries with backoff
(30 s, doubling, up to `hub_refresh_seconds`). `cache_file`, when set, keeps
the last good data (with each repo's fetch time) so a restart with no
network still shows it. Unknown or missing fields are ignored.

Each field is taken from the stanza first, then the hub, then the built-in
family table. `/_router/status` and `/v1/models` rows carry `family` and `info`:
`icon_url`, `owner`, `params`, `licence`, `context_length`, `modality`, `hub`
and `hub_url` (a link to `https://huggingface.co/<id>` or
`https://modelscope.cn/models/<id>`, shown as "from Hugging Face" / "from
ModelScope" whenever a repo id is known), plus what the local command line
shows: `quant` (from a `--model` GGUF name) and `context_length` (from
`--ctx-size`) for non-image models, `size` (`-W`/`-H`) and `steps` for image
models. The catalog draws `icon_url` only as an `<img>` and only when it is an
http(s), relative or `data:image/` URL, and the hub link only when it passes the
same check. Remote rows have no stanza here: they use the `hf_repo` the peer
advertises in its telemetry (`hf_repos`).

## Still out of scope

- Preempting a generation that is already in flight.
- Auth or TLS on the mesh.
- Consensus and node autoscaling.
