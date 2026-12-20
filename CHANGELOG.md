# Changelog

All notable changes to this project are recorded here.
Format: [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/). Versions: [SemVer 2.0.0](https://semver.org/spec/v2.0.0.html).
Dates are YYYY-MM-DD (AEST).

Tags: `v0.1.0` (back-filled from the merges on `master` up to 2026-11-22, re-pointed onto the rewritten history), `v0.2.0` (22 Nov 2026), `v0.3.0` (22 Nov 2026) `v0.4.0` (26 Nov 2026) and `v0.5.0` (20 Dec 2026). Cut a release by tagging `master` and pasting the version's section into the release body.

## [Unreleased]

Nothing yet.

## [0.5.0] - 2026-12-20

### Upgrade notes

- **Breaking:** the `-overlay` command-line flag is gone (see Removed). A unit that passes it now fails to start with `flag provided but not defined: -overlay`. Merge the overlay into the main config before upgrading. Config keys from the retired `pools:`, `filters:` and `catalog.metadata_url` are ignored, not rejected, so an old config still loads.
- Every new feature is off until configured: `activity`, `variants`, `discover_models`, `pause_state_file`, `sampling_defaults` and `otel`. A binary-only swap changes behaviour in two ways: client keys no longer reach peers (#243), and `/v1/models` reports deployment metadata (#241).
- `/_router/pause`, `/_router/resume` and `DELETE /_router/activity/{id}` are control routes. Keep `security` set on any node that is reachable beyond the operator.

### Security

- Client credentials no longer reach peers (#243). `Authorization`, `x-api-key` and `Proxy-Authorization` are removed from every request to a peer (proxied requests, `/_router/load`, job polls, telemetry), so a key that opens this router never reaches another node or a hosted upstream such as OpenRouter. New per-peer `api_key_env` sends the peer's own key as `Authorization: Bearer`; config check fails when the named variable is unset. Local backends still receive the client's header.

### Added

- Activity history on disk (#247): `activity.store` (off by default; 500 MB and 14 days when on) writes finished rows and captures to a rotating JSON-lines file and restores them at start-up. Hourly charts of tokens, requests, errors and queue / prefill / decode time, plus a per-model table, from the new `GET /_router/activity/series`. `DELETE /_router/activity/{id}` forgets one capture. `activity.no_capture` names keys, addresses or peers whose bodies are never kept, here or on a peer the request spills to.
- Smaller model variants (#244): a stanza may list `variants` (lower quant or shorter context, largest first). When the full model will not fit, even after evicting stale models, the router starts the largest variant that fits without evicting anything, so an idle model stays loaded and a busy one is never touched. No swap-up while it runs. Status shows `variant`; `/v1/models` reports the running variant's context.
- Operator pause and resume (#245): `POST /_router/pause[/{model_id}]` and `/_router/resume[/{model_id}]`. A paused node or model takes no new requests (clients spill to a peer that has the model, else `503` with `Retry-After`; peer loads are refused), running requests finish, and `?unload=true` unloads once they do. Peers see it in telemetry and skip it. `pause_state_file` keeps it across restarts. Shown in status, `/metrics` (`model_router_paused`) and the dashboard (Pause node toggle, per-model Pause / Resume).
- Model lists for OpenAI-compatible peers (#246): `discover_models: true` fetches the peer's own list at start-up and every `peer_discover_seconds` (default 3600), sending the peer's `api_key_env` key. `include` globs (required) and `exclude` globs pick the ids; `*` crosses `/`. Discovered models route and show on `/v1/models` with the limits the upstream reports. A failed fetch keeps the last good list and is logged once.
- Per-model recommended sampling values (#241): stanza `sampling_defaults` (`temperature`, `top_p`, `top_k`, `min_p`, `typical_p`, presence, frequency and repetition penalties), optional `thinking_sampling_defaults` per `reasoning_effort` level, and optional seeding from a Hugging Face `generation_config.json`. Applied only to the fields a generation request leaves out; a client value, even `null`, always wins. Off unless configured, and the body is otherwise passed on byte for byte.
- `/v1/models` deployment metadata in OpenRouter field names (#241): `context_length` (stanza, else what the running backend reports via `/props` or `/v1/models`, else `--ctx-size`), `max_completion_tokens`, `top_provider`, `architecture` input and output modalities, `thinking_levels`, `supported_parameters`, `default_parameters` and `meta.modelrouter.hf_repo`. Omitted when unknown. Peers advertise it in telemetry (`model_meta`), so remote rows carry it too.
- Operator UI effects (FX) now animate: a PlanHQ-style 8-bit pixel-block field behind the page that lights up under the pointer and sparkles while idle, a rolling CRT beam with scanlines and vignette, pulsing heading glow, blinking block cursors, status-dot pulse, stat-card sweeps and a CRT power-on and view tune-in. FX defaults off under reduced motion, more contrast and forced colours; switching it on by hand overrides reduced motion for that page load only. Nothing is stored.
- Optional OpenTelemetry trace export (`otel:` config block and the standard `OTEL_EXPORTER_OTLP_*` env vars), off by default: one OTLP/HTTP JSON span per proxied generation request with GenAI model, token usage, time to first token, duration, target and status, ready for Langfuse v4. Session, user and trace name from `X-Langfuse-*` / `X-Session-Id` headers or body `metadata`; prompt and completion export only with `capture_content: true`; peer spills are exported once. Export never blocks requests: spans drop and are counted on `/metrics` (`model_router_otel_spans_exported_total`, `model_router_otel_spans_dropped_total`). Startup-only, no new dependencies. See `docs/trace-export.md`.

### Changed

- Operator UI palette and type: deeper screen, three surface steps, hard 8-bit offset drop shadows, larger bold uppercase headings, green-tint labels instead of blue, zebra table rows, and a content column that grows to 2200px with a larger type step on 1800px+ and 2400px+ screens.
- Converted the six plain-prose image caption enhancer profiles (`z-image`, `z-anime`, `krea2`, `flux2-klein`, `flux3-klein`, `qwen-image-2.1`) from per-profile Go files to embedded text templates under `internal/router/prompts/`.
- Split `internal/router/router.go` into focused files (`router.go`, `eviction.go`, `local_proxy.go`, `peer_proxy.go`, `catalog_status.go`).
- Split `internal/config/config.go`, `internal/router/activity.go`, and `internal/router/server.go` into focused files (`schema.go`, `stanza.go`, `parse.go`, `config.go`; `activity.go`, `activity_proxy.go`, `activity_stats.go`, `activity_images.go`, `activity_stream.go`; `wsConn`/`wsFrames` moved to `realtime.go`, `handleMetrics` to `metrics.go`).
- Archived one-off `deploy/` benchmark/graft scripts, unused `llama-server.wrapper.*` files, `overlay-split.py`, and offline `nugget` files under `archive/` for 90-day retention (eligible for deletion after 2027-03-13).

### Fixed

- The catalog's context length no longer reads a `taskset -c` CPU list (or another launch wrapper's `-c`) as the model's `-c` context size.
- Fixed a `stopCh`/`stopOnce` data race in `Managed` crash-restart vs `Stop`, and guarded `StateRunning` against concurrent `StateStopping`.
- Fixed a voice library torn-read race by using `sync.RWMutex` and removing `.json` sidecars before `.wav` clips on delete.
- Fixed async job `DELETE` on non-adapter backends to release model occupancy before flushing the HTTP response, matching the `sdcpp` adapter path.
- Fixed `/v1/models` to return `"data": []` instead of `null` when empty, fixed `Content-Type: application/json` header ordering via `writeJSONStatus`, guarded `ActivityLog.Preview` bounds and `HasCapture` eviction, and hardened `wavSeconds` / `decodeImage` against integer overflow.

### Removed

- Retired the unused `-overlay` runtime config loader (`internal/config/overlay.go`).
- Retired unused `pools:`, `filters:`, and `catalog.metadata_url` config/routing subsystems (`max_instances` kept).
- Removed the duplicate Python `deploy/sd-router-shim` wrapper (and its test suite) and switched `gareths-homelab`'s `fibo-2.0-edit-turbo` stanza to direct `sd-server` + Go `image_pipeline`.
- Removed offline `nugget` peer entries from `configs/digger.yaml` and `configs/nomad.yaml`.

## [0.4.0] - 2026-11-26

### Changed

- Tracked configs for buster, gareths-homelab, nomad and digger were regenerated from the live files. They keep `catalog:` and `hf_repo:`, drop the stale `peers[].models` lists, and digger matches its live 8GB two-stanza setup (`qwen3-0.6b-instruct`, `qwen3-vl-8b`). Buster gains `qwen38-flash-next-v30` and `sensenova-u1.6-8b-mot`. The normalised address-blind diff against each live file is empty (#223).
- `docs/vram-fit-ladder.md`: the `model_id` catalog now includes those two buster stanzas. The Krea 2 and Z-Image research pages no longer treat digger's old community fine-tunes as present in the tracked fleet configs (#223).
- Kev-9B smoke test on buster's RTX 3090 passed (`111.6 ms` p50 for 3 questions, `35.4 ms` p50 for 1 choice question, `16,532 MiB` VRAM). Updated `configs/kev-9b.example.yaml`, `deploy/backends.md`, `docs/research/decision-models.md`, ADR 0004, `SPEC.md` and `README.md` with the measured numbers, verified GGUF hash/revision, and the requirement to use `/home/kevyn/infra/llama.cpp-olala/build/bin/llama-server` because `/opt/ai/bin/llama-server` (`llama.cpp-unified`) lacks `/v1/systemone` (Refs #225).
- Deploy docs now describe the fleet they deploy to: the four nodes that run the router, the binary/config pairing rule with its real failure message, the tracked-vs-live diff recipe, and a flowchart for the binary upgrade. The `model_id` catalog and the VRAM ladder's hardware note follow the live configs (#222).

### Added

- `deploy/swap-over.md`: "Config and binary move together" and "Check a tracked config against a live node" (#222).
- `api_type: decision` with `decision_style: systemone`: decision models (Kev-9B as the fixture) are served on `POST /v1/systemone`, passed through unchanged. A malformed request is a 400 and a malformed reply a 502, both naming the model; probabilities and confidence reach the client byte for byte, and a 402 or 403 is never retried. A model-less `/v1/systemone` request takes the decision default. The Playground has a Decision tab, Activity rows show each answer and the lowest confidence, and `cmd/fake-model` answers `/v1/systemone`. Example stanza `configs/kev-9b.example.yaml`; research in `docs/research/decision-models.md`, design in ADR 0004. No node config changes (#225).

## [0.3.0] - 2026-11-22

### Added

- `image_pipeline.caption: z-image`: txt2img prompts for Z-Image stanzas are expanded into detailed prose by the enhancer model, falling back to the original prompt verbatim. Enabled on the tracked Z-Image base and Juggernaut Z Fast stanzas (#205).
- `image_pipeline.caption: z-anime`: txt2img prompts for Z-Anime stanzas, including booru-style tag lists, are rewritten into front-loaded descriptive prose, falling back to the original prompt verbatim. Enabled on the tracked `z-anime-turbo` stanzas (#206).
- `image_pipeline.caption: krea2`: txt2img prompts for Krea 2 Turbo are expanded into one natural-language paragraph following the vendor's expansion rules, falling back to the original prompt verbatim. Enabled on the tracked `krea-2-turbo` stanzas; the character creator, Ostris edit and Krea 2 fine-tune stanzas stay unenhanced (#207).
- `image_pipeline.caption: flux2-klein`: txt2img prompts for FLUX.2 Klein are expanded into one English prose paragraph following the vendor's Klein guidance (subject first, detailed lighting, quoted text and hex colours kept exact), falling back to the original prompt verbatim. Klein does no prompt upsampling of its own. Enabled on the two tracked `flux2-klein` stanzas; edits stay as written (#209).
- `image_pipeline.caption: fibo-2.0`: txt2img prompts for Fibo 2.0 are rewritten into Bria's structured VGL JSON caption, checked against the researched schema and sent compact; a prompt that is already JSON passes through, and a failed enhancer call sends the original prompt verbatim. img2img and inpaint edits are left alone. Enabled on the tracked `fibo-2.0-edit-turbo` stanzas (#211).
- `image_pipeline.caption: flux3-klein`: txt2img prompts for FLUX.3 Image Klein are expanded into the long scene caption the vendor's prompt upsampler writes, falling back to the original prompt verbatim. Enabled on the tracked `flux3-klein` stanzas; img2img and edit prompts stay unenhanced (#210).
- `image_pipeline.caption: qwen-image-2.1`: txt2img prompts for Qwen-Image 2.1 are expanded into one long English description following the vendor's text-to-image rewriter, with on-image text kept exact and in its own script, falling back to the original prompt verbatim. Enabled on the tracked `qwen-image-2.1` stanza; `qwen-image-edit-2511` stays unenhanced (#208).

### Fixed

- `z-anime-turbo` no longer advertises `img2img`. The live sd-server build aborts on Z-Image edit because positional embeddings omit the reference tokens (#203). The Playground Image tab offers Generate only for that model. A tested patch and build script are in `third_party/stable-diffusion.cpp`. The stanza stays generate-only until a deploy of that binary is approved.
- `/_router/status` and `/v1/models` always publish a `capabilities` array, including an empty one, so a model with no flags is not treated as "inherit every other model's flags". The Image tab follows the selected model's flags (or the `path_default` stanza on Path default).
- A stanza whose backend dies mid-request is reloaded on the next request, without a manual unload. Covered by a test (#203).

### Changed

- The image caption step is now a table of prompt profiles keyed by `image_pipeline.caption`; ideogram4 behaviour is unchanged (#205).

- Brought the docs up to the docs standard: a docs index, diagrams, page stamps and backlinks, and the docs rule in `AGENTS.md` (#185).

## [0.1.0] - 2026-11-22

### Added

- One static router binary per node, configured by YAML: on-demand backend loading, supervision, idle unload and a per-GPU VRAM ledger.
- Peer mesh: telemetry pull, spill to a peer when the local node is full or lacks the model, and optional LAN discovery.
- Per-GPU `headroom_mb` the node never books (#4).
- Start cooldown that refuses a model which just failed to start (#2).
- A failed load walks on to the next router peer (#5).
- Load progress streamed to chat clients while a model starts (#17).
- Operator WebUI: live Logs page (#14), tabbed Playground (#24), activity previews and live views (#56), media-aware Activity rows for audio, video and realtime (#70).
- Async video and music or sound-effect job APIs, speech with a voice library, transcription and realtime sessions.
- Deployed stanzas on the main node for transcription (#74), speech and voice cloning (#79) and the realtime voice cascade (#82).

### Fixed

- Activity shows only generation requests, not metrics or static asset polling (#6).
- Activity thumbnails load for image generations whose response capture was truncated (#62).
- Activity origin and peer filters no longer hide every row (#186).
