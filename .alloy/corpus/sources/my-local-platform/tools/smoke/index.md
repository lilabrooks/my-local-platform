---
title: smoke
category: tool
tags: [smoke-test, integration-check, cli, kafka, aws, relay-verification, observability, ci-gate]
related: []
last_verified: "2026-09-10"
complexity: medium
source: "my-local-platform:tool/smoke"
source_ref: "01dc5b8f967f2df939bd0b5b81053e08c427bb14"
source_hash: "6ed36a1d15176dcf932993ba4c2deacd06db2f61c111077212ba0af9d457106e"
source_contract: "934736f6902a99230e5e55da0bae8092e0874ca781a70e0880ed245e8cc76118"
---

# smoke

## Purpose

`smoke` is a standalone Go CLI utility (module `github.com/lilabrooks/my-local-platform/smoke`) that verifies every
component of the local platform end to end. Every check writes something to the real component and reads it back, so
a pass means the component actually works rather than merely accepting a TCP connection — that distinction is the
whole point of the tool (`internal/checks` package doc). It exits non-zero if any check fails, which makes it usable
as a CI gate.

The module ships two entrypoints:

- `cmd/smoke` — the general component health check (S3, SNS→SQS, SES, Kafka, RabbitMQ, Postgres, Relay).
- `cmd/relay-verify` — a separate, stateful relay verification harness (currently one subcommand, `ordering`) that
  proves a stronger guarantee than a single-shot check can: steady-state delivery ordering across many events.

## Usage

### `cmd/smoke`

Takes no CLI flags — it is configured entirely through environment variables via `internal/platform.Load()` (see
Configuration Reference below).

1. Loads configuration and prints a one-line summary (`smoke check  aws=... region=... kafka=...`).
2. Best-effort starts OTLP tracing (`internal/platform.InitTracing`). If the collector can't be reached, it prints
   `telemetry disabled: <err>` and continues — losing telemetry must not mask component health.
3. Runs these checks, in this order, each under its own `checkTimeout` of 45s: `S3`, `SNSToSQS`, `SES`, `Kafka`,
   `RabbitMQ`, `Postgres`, `Relay`. One check failing does not stop the others — `checks.Run` collects a `Result` per
   check regardless of outcome, so a single run shows the whole picture. If tracing started, the whole run is wrapped
   in a `smoke.run` span and each check in its own `check.<name>` span (`checks.Instrument`).
4. `checks.Report` prints a colored `PASS`/`FAIL` line per check with its name, elapsed milliseconds, and detail
   string (and the error, for failures).
5. Exit codes: `0` and `all components healthy` if every check passed; `1` and
   `some checks failed -- \`make up\` and \`make seed\`, then retry` if any check failed.

### `cmd/relay-verify`

```
usage: relay-verify ordering [--events N] [--tenant TENANT]
```

- Only the `ordering` subcommand is recognized. Missing or unrecognized `os.Args[1]` prints the usage string to
  stderr and exits `2`.
- Flags (`internal/relayverify.ParseOrderingOptions`), each falling back to an environment variable, then a default:
  - `--events` / env `EVENTS` — number of events to post; default `40`; must parse as a positive integer.
  - `--tenant` / env `TENANT` — tenant whose delivery order to verify; default `globex`; must be non-empty.
    `globex` (not `acme`) is the default deliberately: `acme` has a second subscription at `/hooks/flaky`, and relay
    only commits after every subscriber reaches a terminal state, so `acme` would measure the retry schedule instead
    of pure ordering.
  - Flags take no positional arguments; extra args are a parse error.
- `Ordering` (`internal/relayverify/ordering.go`):
  1. Checks relay's `GET {RELAY_INGEST_URL}/readyz` and the sink's `GET {SinkURL}/healthz`; either failing to return
     `200` produces an error telling the caller to `run 'make up-apps'`.
  2. Resets the sink's injected latency/failure rate (`POST /control` with `{"latency_ms":0,"fail_rate":0}`) and
     clears its delivery history (`DELETE /received`) so an earlier demo run can't skew timing.
  3. Posts `Events` events one at a time to `POST {RELAY_INGEST_URL}/v1/events` (`tenant_id`, `type:
     "ordering.check"`, `data: {seq, marker}`), each waiting for its `202` before the next begins — concurrent posts
     would leave accepted order undefined.
  4. Polls `GET {SinkURL}/received` (default 60s timeout, 1s interval) until at least `Events` of this run's own
     marker have arrived, filtering to `/hooks/ok` deliveries with a `2xx` status and this run's `marker`.
  5. Asserts the delivered sequence exactly equals `1..Events` in order; on mismatch it prints the first diverging
     position and the whole delivered sequence, then returns an "out of order" error.
  6. On success prints `PASS <N> events for <tenant> delivered in the order they were accepted`, plus a note that
     this only proves steady-state ordering with one consumer — ordering across a consumer-group rebalance is
     "the other half of issue #54", verified separately by `scripts/verify-ordering-rebalance.sh` (referenced in the
     source; its own logic is outside this bundle).
- Exit codes: `2` for a usage/flag error; `1` (printed as `FAIL <err>` in red) for any other failure (unreachable
  dependency, timed-out delivery, out-of-order delivery); `0` on success.

## Internal Packages

### `internal/checks` — the seven component probes plus the runner

- **`S3`** — puts an object (`smoke/<unix-nano>.txt`) to `cfg.Bucket`, gets it back, and compares bytes.
- **`SNSToSQS`** — resolves `cfg.TopicName`/`cfg.QueueName`, purges the queue, publishes a unique marker, and polls
  (up to 20s) for it to arrive on the queue — proving the fanout wiring, not just the publish.
- **`SES`** — verifies the sender identity (`cfg.SESSender`) and sends one message to `someone@localhost.test`.
  Explicitly skipped when `cfg.UsingRealAWS()` is true ("skipped against real AWS (would send actual email)"),
  because SES sandbox mode would reject the send anyway and a live send is a side effect this check shouldn't cause.
- **`Kafka`** — produces one message to `cfg.KafkaTopic` (`BatchSize: 1`, `RequiredAcks: kafka.RequireAll` so the
  produce response carries the assigned partition/offset), then reads back that exact record with a fresh reader
  seeked directly to it — no consumer group, so cost is one fetch regardless of topic size. A source comment records
  that an earlier version joined a fresh consumer group and scanned from `FirstOffset`, so consume time grew with
  the topic (~10s on a clean topic, ~31s once the topic held 60,001 messages — issue #1).
- **`RabbitMQ`** — declares a durable queue `mlp.smoke`, publishes a marker with `DeliveryMode: amqp.Persistent`, and
  consumes it back (20s timeout).
- **`Postgres`** — creates `smoke_check (id bigserial PK, marker text, created_at timestamptz)` if missing, inserts a
  marker row, reads it back by id, and also reports the server's `SHOW server_version`.
- **`Relay`** — the deepest check; drives relay's whole webhook pipeline against the seeded tenant `acme` (which has
  one healthy subscriber and one that always fails):
  - **Poison-record proof**: produces a malformed-JSON record directly onto `cfg.RelayTopic`
    (`{"poison":"<marker>` — deliberately truncated), then reads forward on `cfg.RelayDLQTopic` from its pre-publish
    end offset until it finds a dead letter whose `source` (topic/partition/offset) matches. It asserts the dead
    letter preserves the original timestamp, key (and its SHA-256 + byte count, un-truncated), raw value (and byte
    count, un-truncated), infers no tenant ID from the invalid bytes, and gives a reason containing `undecodable`.
  - **Idempotent concurrent ingest**: posts the same `idempotency_key` from two goroutines concurrently to
    `POST {RelayIngestURL}/v1/events`; both must return the same event ID, and a `relay_events` row for
    `(tenant_id='acme', idempotency_key)` must show exactly one claimed, published row matching that ID
    (`checkDurableIdempotencyClaim`, direct Postgres query). It also counts records on `cfg.RelayTopic` since the
    check started and asserts the event was published exactly once, proving the concurrent requests collapsed to a
    single publish rather than merely returning the same ID.
  - **Delivery + dead-letter proof**: polls the sink's `GET /received` until the healthy subscriber
    (`/hooks/ok`) has the event with the matching `marker` and `type: "smoke.check"`, and separately awaits the
    event's dead letter on the DLQ topic (must carry a non-empty `reason`).
  - **Attempt history**: fetches `GET {RelayIngestURL}/v1/events/{id}/attempts` and asserts exactly 4 attempts total,
    with per-subscription attempt numbers strictly increasing, at least one `delivered` attempt on a `/hooks/ok`
    URL, and at least one `exhausted` attempt on a `/hooks/flaky` URL.
  - **Optional trace proof**: when `cfg.RequireTraces` is set, polls the configured Tempo instance
    (`GET {TempoURL}/api/traces/{traceID}`) until one trace contains a `relay.ingest`, `kafka.produce`, and
    `relay.consume` span for this event, plus exactly one `relay.webhook.attempt` span per persisted
    `(subscription_id, attempt_number)` pair — a stricter "one span per attempt" bar than "some attempt span exists",
    chosen specifically to catch per-attempt spans collapsing into one.
- **`runner.go`** — `Check{Name, Run}` / `Result{Name, Detail, Err, Elapsed}`; `Run` executes checks sequentially,
  each under its own `context.WithTimeout`; `Report` prints the PASS/FAIL table and returns whether every check
  passed; `Instrument` wraps each check in a span but deliberately keeps everything the check itself produced
  (subscriber URLs, HTTP bodies, decoded records) off the span — only the check name, duration, and a bounded
  `error.type` classification (from `platform.ErrorType`) are recorded. A source comment cites a live Tempo trace on
  2026-09-03 that leaked a dead-lettered subscriber URL onto a `check.detail` span attribute, which is why this
  boundary is enforced by a dedicated recorder test (`runner_test.go`) rather than left to convention.

### `internal/platform` — shared configuration and tracing

- **`config.go`** — `Config` is resolved entirely from environment variables (`Load()`), so the same binary runs
  against the local stack, a container in the compose network, or real AWS. `UsingRealAWS()` is `true` only when
  `AWSEndpoint` is empty, which happens only when `MLP_USE_REAL_AWS=1` is set — an unset/empty `AWS_ENDPOINT_URL`
  always falls back to the local emulator default rather than being read as "use real AWS", and the real-AWS opt-in
  wins even over an explicitly-set local endpoint.
- **`telemetry.go`** — `InitTracing` wires an insecure OTLP/gRPC exporter (batched, 1s batch timeout) and returns a
  tracer plus a `shutdown` func the caller must invoke before exit to flush pending spans. `ErrorType` classifies an
  error into one of a fixed, content-free set of tokens (`timeout`, `canceled`, `connection_refused`,
  `connection_reset`, `dns`, `http_request`, `error`) — deliberately never derived from the error's own message text.

### `internal/relayverify` — the `relay-verify ordering` harness

- **`ordering.go`** — flag/env parsing and the `Ordering` verification flow described under Usage above.
- **`sink.go`** — `SinkClient`, the HTTP surface the harness shares with the smoke `Relay` check's own sink polling:
  `Health` (`GET /healthz`), `ResetControl` (`POST /control`), `ClearReceived` (`DELETE /received`), `Received`
  (`GET /received` → `[]Delivery`). `Delivery.UnmarshalJSON` accepts both a nested JSON object and a JSON string
  containing that object for the `data` field (matching what the shell-based verification produces); malformed
  `data` decodes to a `nil` map rather than failing the whole response, so one bad record can't hide the rest.

> ⚠️ GAP: `scripts/verify-ordering-rebalance.sh` (referenced from `ordering.go`'s success message) and
> `scripts/with-compose-env.py` (exercised by `internal/platform/compose_env_test.go`, which asserts it preserves
> dotenv values containing `#`/`$`/spaces/empty-values and filters environment keys to only those requested) are not
> part of this bundle's source files, so their own behavior is not verified here beyond what these two source files
> assert about them.

## Dependencies

**External systems** (all local-first; each check's target is configurable, see Configuration Reference):

- AWS S3, SNS, SQS, SES — via `aws-sdk-go-v2` (`config`, `credentials`, `s3`, `ses`, `sns`, `sqs`), pointed at a
  local emulator by default (path-style S3 addressing, static dummy credentials) or real AWS when opted in.
- Kafka — via `github.com/segmentio/kafka-go`.
- RabbitMQ — via `github.com/rabbitmq/amqp091-go`.
- Postgres — via `github.com/jackc/pgx/v5`.
- relay and its sink — plain `net/http`, JSON over HTTP (`apps` compose profile; the `Relay` check and the
  `relay-verify ordering` harness both talk to the same ingest and sink surfaces, and `relay-verify` additionally
  requires them where the general `Relay` check treats an empty `RelayIngestURL` as an explicit skip).
- OpenTelemetry — `go.opentelemetry.io/otel` (+ `otlptracegrpc`, `sdk/trace`, `semconv`) for tracing, and the Tempo
  HTTP query API (`GET /api/traces/{id}`) for the `Relay` check's optional trace assertion.

**Configuration Reference** (`internal/platform/config.go`, all via `Load()`/environment):

| Variable | Default | Used for |
|---|---|---|
| `AWS_ENDPOINT_URL` | `http://localhost:4566` | AWS emulator endpoint (empty only via the real-AWS opt-in below) |
| `AWS_DEFAULT_REGION` | `us-east-1` | AWS SDK region |
| `MLP_USE_REAL_AWS` | (unset) | `1` is the only value that opts into real AWS; anything else stays local |
| `MLP_BUCKET` | `mlp-artifacts` | `S3` check bucket |
| `MLP_TOPIC` | `mlp-events` | `SNSToSQS` check SNS topic name |
| `MLP_QUEUE` | `mlp-events-q` | `SNSToSQS` check SQS queue name |
| `MLP_SES_SENDER` | `platform@localhost.test` | `SES` check sender identity |
| `KAFKA_BOOTSTRAP` | `localhost:9092` | Kafka brokers (comma-separated) for `Kafka` and `Relay` |
| `MLP_KAFKA_TOPIC` | `mlp.events` | `Kafka` check topic |
| `RELAY_INGEST_URL` | `http://localhost:8082` | relay ingest base URL; an explicitly-empty value disables the `Relay` check in `cmd/smoke` (preserved as empty rather than defaulted) but `relay-verify ordering` still falls back to the same default URL |
| `MLP_RELAY_TOPIC` | `mlp.relay.deliveries` | topic `Relay` publishes/counts records on |
| `MLP_RELAY_DLQ_TOPIC` | `mlp.relay.deliveries.dlq` | dead-letter topic `Relay` reads from (must have exactly 1 partition) |
| `SINK_URL` | `http://localhost:8084` | sink base URL used by `Relay` and `relay-verify ordering` |
| `RABBITMQ_URL` | `amqp://guest:guest@localhost:5672/` | `RabbitMQ` check |
| `DATABASE_URL` | `postgres://platform:platform@localhost:5432/platform?sslmode=disable` | `Postgres` check and `Relay`'s idempotency-claim query |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | `http://localhost:4317` | OTLP/gRPC trace exporter target |
| `TEMPO_URL` | `http://localhost:3200` | Tempo query API for the `Relay` check's optional trace assertion |
| `MLP_SMOKE_REQUIRE_TRACES` | `0` | `1` turns on the `Relay` check's Tempo trace assertion (`RequireTraces`) |
| `OTEL_SERVICE_NAME` | `smoke` | service name attached to emitted spans |

`relay-verify ordering` additionally reads `EVENTS` and `TENANT` (see Usage), overridable by `--events`/`--tenant`.

## Related

> ⚠️ GAP: no other corpus documents exist yet to cross-reference — this is the first unit documented in this
> corpus, and the bundle's Cross-Reference Context reports no candidates. The `relay` and `sink` services this tool
> exercises (`service/relay`, `service/sink` in `alloy discover`'s listing) are the natural future cross-references
> once documented.
