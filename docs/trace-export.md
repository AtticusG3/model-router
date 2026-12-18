[Docs home](README.md) › Trace export (OpenTelemetry / Langfuse)

# Trace export (OpenTelemetry / Langfuse)

> **Type:** Reference · **Audience:** operators · **Last reviewed:** 2026-12-18 · **Owner:** @kevyn

The router can send one OpenTelemetry span per proxied generation request to
an OTLP/HTTP collector. Langfuse v4 accepts OTLP/HTTP directly, so every
request that passes through the router shows up there with its model, token
usage, time to first token, duration, target and status. Clients do not
change.

It is **off by default**. With no `otel:` block and no OTLP env vars set, the
router exports nothing, adds no headers and renders no `otel` metrics.

## Config

```yaml
otel:
  enabled: true
  # OTLP/HTTP base URL; /v1/traces is appended.
  endpoint: http://<langfuse-host>:3000/api/public/otel
  headers:
    # Basic auth is base64("<public key>:<secret key>"). Keep it in the
    # environment: ${VAR} is expanded at load, and an unset VAR fails the load.
    Authorization: ${LANGFUSE_OTLP_AUTH}
    x-langfuse-ingestion-version: "4"
  service_name: model-router   # default
  capture_content: false       # default; see "Prompts and completions"
```

| Key | Default | Meaning |
|---|---|---|
| `enabled` | unset | `true` turns export on, `false` turns it off even if OTLP env vars are set. Unset: on only when an OTLP endpoint env var is set. |
| `endpoint` | none | OTLP/HTTP base URL. `/v1/traces` is appended unless already there. |
| `traces_endpoint` | none | Full traces URL, used as given. Wins over `endpoint`. |
| `headers` | none | Sent with every export. `${VAR}` values come from the environment. Never logged, shown in the UI or put in Activity captures. |
| `service_name` | `model-router` | `service.name` resource attribute. The node name goes in `service.instance.id` and `host.name`. |
| `capture_content` | `false` | Export prompts and completions. |
| `queue_size` | 2048 | Spans waiting to send. A full queue drops the span and counts it. |
| `batch_size` | 256 | Spans per export POST. |
| `flush_interval_seconds` | 2 | Longest a queued span waits before it is sent. |
| `export_timeout_seconds` | 10 | Bound on one export POST. |

Only OTLP/HTTP with JSON bodies is sent. OTLP/gRPC is not supported; Langfuse
does not take it either.

### Environment variables

The standard variables are read when the file does not set the field:

| Variable | Used for |
|---|---|
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | Full traces URL. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Base URL; `/v1/traces` is appended. |
| `OTEL_EXPORTER_OTLP_HEADERS`, `OTEL_EXPORTER_OTLP_TRACES_HEADERS` | `key=value,key=value`, values URL-encoded. |
| `OTEL_SERVICE_NAME` | `service.name`. |
| `OTEL_SDK_DISABLED=true` | Switches export off whatever the file says. |

**Precedence:** the file wins for every field it sets. Endpoint order is
`traces_endpoint`, `endpoint`, `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`,
`OTEL_EXPORTER_OTLP_ENDPOINT`. Headers merge: env headers first, then
`otel.headers`, so a file key replaces the same env key.

### Reload

`otel:` is read at startup only. A reload (file watch, `SIGHUP` or
`POST /_router/reload`) keeps the running values and logs that a restart is
needed, the same as `listen`, `security` and `telemetry`.

## What is traced

One span per client request the node proxies, for every generation path the
Activity page logs: chat and text completions, `/v1/responses`,
`/v1/messages`, embeddings, rerank, images, speech, transcription, music,
video job submits, System One decisions, plus realtime websocket sessions.
Streaming (SSE) and non-streaming replies are both covered, for local
backends and for requests spilled to peers.

Not traced: control and status routes (`/_router/*`, `/v1/models`, `/health`,
`/metrics`), job polls and downloads, and requests the router answers itself
without proxying (a 404 for an unknown model, a 413 body cap, a 503 when no
node can take the model).

### Attributes

| Attribute | From |
|---|---|
| `gen_ai.operation.name` | Path: `chat`, `text_completion`, `embeddings`, `rerank`, `image_generation`, `audio_generation`, `transcription`, `video_generation`, `decision`, `realtime`. |
| `gen_ai.provider.name`, `gen_ai.system` | `model-router`. |
| `gen_ai.request.model` | The request body's `model`, else the routed model. |
| `gen_ai.response.model` | The reply's `model`, when it has one. |
| `gen_ai.usage.input_tokens`, `gen_ai.usage.output_tokens`, `gen_ai.usage.cache_read.input_tokens` | Usage and timings, as on the Activity page. |
| `gen_ai.server.time_to_first_token`, `model_router.ttft_ms`, `langfuse.observation.completion_start_time` | First streamed token, else the backend's `prompt_ms`. |
| `langfuse.observation.type` | `generation`, `embedding` or `span`. |
| `http.request.method`, `url.path`, `http.response.status_code` | The client request and the status it got. |
| `model_router.target`, `model_router.model`, `model_router.from_peer`, `model_router.streaming`, `model_router.duration_ms`, `model_router.tokens_per_second` | Router detail. |

The span status is error, with `langfuse.observation.level=ERROR` and
`error.type`, on a 4xx or 5xx reply (`upstream` for 502 and 504) and when the
client disconnects before the reply ends.

### Sessions, users and trace names

| Langfuse field | Header | Body fallback |
|---|---|---|
| Session (`session.id`, `langfuse.session.id`, `gen_ai.conversation.id`) | `X-Langfuse-Session-Id`, then `X-Session-Id` | `metadata.session_id` |
| User (`user.id`, `langfuse.user.id`) | `X-Langfuse-User-Id` | `metadata.user_id`, then OpenAI `user` |
| Trace name (`langfuse.trace.name`) | `X-Langfuse-Trace-Name` | `metadata.trace_name` |

Requests that share a session id are grouped into one Langfuse session; each
request is its own trace. `X-Langfuse-*` headers are stripped before a
request reaches a backend or an `openai`-kind peer. They are kept on a
forward to a router peer. `X-Session-Id` is passed through, since some
backends use it.

### Peer hops and trace context

The node the client hit exports the span. When it spills a request to a
router peer it sends `X-Model-Router-Traced: 1`, and the peer does not
export a second span. A client's W3C `traceparent` is honoured: the router's
span joins that trace as a child. The router sends its own `traceparent` on,
so a backend that traces lands under the router's span.

## Prompts and completions

`capture_content: true` adds `langfuse.observation.input` (the request body)
and `langfuse.observation.output` (the reply body, or the joined text deltas
of a streamed chat reply). Both are clipped with the same limits as the
Activity capture (256 KB, long fields such as base64 images shortened in
place). Media replies (audio, video) never export their bytes. Request
headers are never exported. Leave this off unless every client using the
router is fine with its prompts being stored in the collector.

## Failure behaviour

Export never blocks or fails a request. Spans go onto a bounded queue and are
built and posted on one background goroutine. When the queue or its memory
cap (64 MB of held bodies) is full, or the collector is down, slow or
returns an error, the spans are dropped and counted, and requests carry on
as normal. Export errors are logged at most once a minute, with the status
only. On shutdown the router flushes queued spans for up to 5 seconds after
the HTTP server stops, then counts the rest as dropped.

`/metrics` (and `/_router/metrics`) gain these series when export is on:

| Series | Type |
|---|---|
| `model_router_otel_spans_exported_total` | counter |
| `model_router_otel_spans_dropped_total` | counter |
| `model_router_otel_export_failures_total` | counter (failed POSTs) |
| `model_router_otel_queue_spans` | gauge |

## Set up with Langfuse

1. In Langfuse, open the project's settings and create an API key pair.
2. Put `base64("<public key>:<secret key>")`, prefixed with `Basic `, in an
   environment variable the router's service can read (for example an
   `EnvironmentFile=` on the systemd unit). Do not put it in the YAML or git.
3. Add the `otel:` block above to the node's config, pointing at the
   Langfuse host, and restart the router.
4. Send a chat request and check `model_router_otel_spans_exported_total`
   rises, then look for the trace in Langfuse.

> **Note:** `model-router -check` reads the same environment as the service.
> With `${VAR}` headers, run it with the unit's env file loaded
> (`set -a; . /opt/ai/config/<env file>; set +a`) or it fails on the unset
> variable, as designed.

## See also

- [README: Config](../README.md#config): the rest of the config file.
- [SPEC: Telemetry](../SPEC.md#telemetry): peer telemetry, a different thing from trace export.
- [Langfuse OpenTelemetry docs](https://langfuse.com/integrations/native/opentelemetry): attribute mapping on the Langfuse side.

## Linked from

<!-- backlinks:start -->
- [model-router](../README.md)
- [model-router docs](README.md)
<!-- backlinks:end -->
