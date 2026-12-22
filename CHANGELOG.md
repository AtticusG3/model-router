# Changelog

All notable changes to this project are recorded here.
Format: [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/). Versions: [SemVer 2.0.0](https://semver.org/spec/v2.0.0.html).
Dates are YYYY-MM-DD (AEST).

Tags: `v0.1.0` (back-filled from the merges on `master` up to 2026-11-22, re-pointed onto the rewritten history), `v0.2.0` (22 Nov 2026), `v0.3.0` (22 Nov 2026), `v0.4.0` (26 Nov 2026), `v0.5.0` (20 Dec 2026), `v0.6.0` (21 Dec 2026), `v0.7.0` (22 Dec 2026) and `v0.7.1` (22 Dec 2026). Pre-1.0: a breaking change bumps the minor version. Release bodies are written from the version's section following the `writing-release-notes` rules, not pasted.

## [Unreleased]

Nothing yet.

## [0.7.1] - 2026-12-22

### Upgrade notes

- Nothing to change: a binary swap is enough. No config keys, flags or routes changed.

### Changed

- Each row of the GPU capacity table is now its own pixel room, instead of the rooms sitting in a strip under the table. The room spans the row's full width, the row takes the room's height, and the row's values are painted on the wall in pixel type: the GPU in a picture frame, Free on poster paper, Total on a plaque, If idle evicted as graffiti, the models on a whiteboard. Wider rows get more furniture. A toggle in the corner of each row collapses it back to plain text until you reopen it or reload; nothing is saved. Screen readers, narrow screens and forced-colours mode still get the plain table. See [Calendar easter eggs](docs/easter-eggs.md). (PR #260)

### Fixed

- The GPU table's Models column says "1 slot", not "1 slots".

## [0.7.0] - 2026-12-22

### Upgrade notes

- Nothing to change: a binary swap is enough. No config keys, flags or routes changed, and nothing new is stored in the browser.

### Added

- Calendar easter eggs in the operator UI (PR #258, PR #259). Under the GPU capacity table, one small pixel room per GPU: a worker carries a crate in when a model starts on that card, types faster as requests come in, and packs up when the model unloads; the bar on the wall is the card's real VRAM use. On holidays the rooms, the tab icon, the loading spinner, the chat placeholder and the sidebar subtitle change, from your computer's date (Australian calendar; Anzac Day and Remembrance Day's minute are still and quiet). Decoration only: nothing is fetched or stored and the API is unchanged. Follows the FX and reduced-motion rules. Preview with `?egg=<day>`. See [Calendar easter eggs](docs/easter-eggs.md).

## [0.6.0] - 2026-12-21

### Upgrade notes

- Nothing to change: a binary swap is enough. No config keys, flags or routes changed.
- The operator UI now keeps two settings in the browser's `localStorage` (`model-router.theme` and `model-router.fx`). Nothing else is stored client-side.

### Added

- Theme switcher in the operator UI (#254, PR #255): Green (the retro look, unchanged), Light and Dark. Light and Dark are plain GOV.UK-style themes with no effects, 16px sans-serif text, underlined links and a high-visibility focus ring, at WCAG 2.2 AA contrast. With nothing saved the UI follows the computer's light or dark setting. The theme and the FX on/off choice are remembered in the browser (`model-router.theme`, `model-router.fx`); nothing else is stored.
- Preview for HTML in Playground chat replies (#256, PR #257). A finished code block gets Copy, and an `html` block (or an untagged page) also gets Preview, which runs it in a sandboxed frame with Reload, Fullscreen and Close. The page gets an opaque origin and no network access, and previewing sends nothing to the router. See [Preview HTML from a chat reply](docs/playground/html-preview.md).

### Fixed

- In the Light and Dark themes, Playground chat replies rendered in the monospace font. They're prose again (#256, PR #257).

## [0.5.0] - 2026-12-20

### Security

- Client API keys no longer reach peers (#243, PR #249). Before, a key sent to this router was forwarded to any peer it spilled to, including hosted upstreams such as OpenRouter. Now `Authorization`, `x-api-key` and `Proxy-Authorization` are stripped on every peer request, and a peer that needs a key gets its own from `api_key_env`. No action needed unless a peer relied on the forwarded key: give it `api_key_env`.

### Breaking

- The `-overlay` command-line flag is removed (cleanup of unused config loaders). A unit that passes it fails to start with `flag provided but not defined: -overlay`. Fix: merge the overlay file into the main config and drop the flag from `ExecStart`. Configs that still carry the retired `pools:`, `filters:` or `catalog.metadata_url` keys load as before; the keys are ignored.

### Added

- Activity history survives a restart (#247, PR #253): set `activity.store`. The page gains hourly charts of tokens, requests, errors and queue / prefill / decode time, and a capture can be deleted. `activity.no_capture` lists keys, addresses or peers whose bodies are never kept.
- Pause and resume a node or one model (#245, PR #250) from the dashboard or `POST /_router/pause` and `/_router/resume`. Running requests finish; new ones go to a peer or get `503`. Add `pause_state_file` to keep a pause across restarts.
- A model that won't fit in free VRAM can start as a smaller variant (#244, PR #252) instead of evicting other models: list `variants` on the stanza, largest first.
- OpenAI-compatible peers can list their own models (#246, PR #251): `discover_models: true` with `include` globs, refreshed hourly.
- Per-model sampling defaults (#241, PR #242): `sampling_defaults` fills only the values a request leaves out.
- `/v1/models` reports context length, max output, modalities and supported parameters (#241, PR #242), in OpenRouter field names.
- Optional OpenTelemetry trace export to Langfuse or any OTLP endpoint (#238, PR #239): `otel:` block, off by default. See `docs/trace-export.md`.
- Animated retro effects in the operator UI (PR #240). Off under reduced motion and forced colours.

### Changed

- The operator UI has a new palette and larger type, and uses the full width of wide screens (PRs #230 to #234).

### Fixed

- `/v1/models` returned `"data": null` instead of `[]` when no models were listed.
- A launch command wrapped in `taskset -c` reported the CPU list as the model's context length (PR #242).
- After deleting an async job, a client that checked straight away could still see the model as busy.
- Rare crashes when a backend restarted while being stopped, or a voice clip was read while being deleted.

### Removed

- The Python `sd-router-shim`; image models use the built-in image pipeline.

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
