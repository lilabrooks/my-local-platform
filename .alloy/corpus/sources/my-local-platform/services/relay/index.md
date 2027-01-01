---
title: relay
category: service
tags: [relay, webhook-delivery, kafka, postgres, dead-letter-queue, msk-iam, opentelemetry, go]
related: [../echo/index.md, ../../validators/k8s-validate/index.md]
last_verified: "2026-09-10"
complexity: advanced
source: "my-local-platform:service/relay"
source_ref: "93c7a0be4c6976292e48cf9c891f89c78311a4a3"
source_hash: "d220f7960ccce07d16f8d71740be36dcd6a0a5ae2f874e0ffba1a134f7d9caff"
source_contract: "64cd534fc3cdd3360351c0c155fa8e6a766f051993db6ebe1a882980d1575e98"
---

# relay

## Purpose

`relay` is the platform's webhook delivery service: it accepts tenant events
over HTTP, durably logs them to Kafka, and fans each one out to a tenant's
subscriber endpoints with signed, retried HTTP POSTs, dead-lettering whatever
cannot be delivered. It ships as one Go module built into three binaries from
a single `Dockerfile`:

- **`relay`** (`cmd/relay/main.go`) — one image, two roles selected by
  `RELAY_MODE`: `ingest` (accept events over HTTP, produce to Kafka) or
  `deliver` (consume from Kafka, POST to subscribers, retry, dead-letter). Per
  the package doc comment, this is deliberately one image with a mode switch
  rather than two binaries, because the two roles share the record format and
  configuration surface, and a Kubernetes Deployment per role is what actually
  separates them at runtime.
- **`relay-bootstrap`** (`cmd/relay-bootstrap/main.go`) — a one-shot job that
  creates/verifies relay's Kafka topics and applies its Postgres schema plus
  seed subscriptions, shared by local development and a short live-AWS
  bootstrap Job.
- **`relay-replay`** (`cmd/relay-replay/main.go`) — an operational CLI that
  resets an *inactive* `relay-deliver` consumer group's committed offsets, to
  replay events from `earliest` or from a given timestamp.

Source comments place the current code at a "M1/M2" stage of a larger,
numbered milestone plan: an M2 demo drives the `demo` retry preset and the
in-cluster observability dashboard; "M3" is named as future work for
event-idempotency deduplication and for parking long retry schedules outside
the in-process stall budget (the `standard`/Svix preset is deliberately
rejected by `ValidateStallBudget` today because it requires that M3 work);
"M4" is named as the AWS/MSK-IAM live-run configuration exercised by
`KAFKA_AUTH_MODE=aws_msk_iam` and the RDS trust bundle baked into the
`Dockerfile`.

> ⚠️ GAP: the milestone plan itself (what M1–M4 fully entail) is not part of
> this bundle's source files; only the fragments referenced above, in code
> comments, could be verified.

## Interfaces

### `cmd/relay` — ingest and deliver modes

Both modes share a startup sequence in `run()`:

1. Read `RELAY_MODE` (`ingest` or `deliver`; any other value is a fatal
   configuration error).
2. Resolve the mode's ordered shutdown sequence (`config.IngestShutdownSequence`
   / `config.DeliverShutdownSequence`) and pull each step's timeout out of it
   (never a separate literal — see Dependencies below).
3. Parse `RELAY_RETRY_DELAYS` (default `"demo"`) and `RELAY_RETRY_JITTER`
   (default `"true"`) into a `config.RetrySchedule`, **in every mode, not just
   deliver** — both Deployments read the same ConfigMap, so a bad value fails
   the rollout in both roles rather than only the one that would notice at
   runtime.
4. Parse `RELAY_DELIVERY_TIMEOUT` (default `"2s"`) and validate the schedule
   against the deliver-mode record-drain budget via
   `schedule.ValidateStallBudget` — checked unconditionally, so an
   incompatible schedule fails an `ingest` pod's startup too.
5. Open a Kafka connection via `kafkatransport.New` using `KAFKA_BOOTSTRAP`
   (default `localhost:9092`), `KAFKA_AUTH_MODE` (default `none`), and
   `AWS_REGION`.
6. Initialize OpenTelemetry tracing via `telemetry.Init` using
   `OTEL_SERVICE_NAME` (default `relay-<mode>`), `DEPLOYMENT_ENVIRONMENT`
   (default `local`), and `OTEL_EXPORTER_OTLP_ENDPOINT` (default
   `http://localhost:4317`).
7. Dispatch to `runIngest` or `runDeliver`.

Every step's timeout is read back out of the configured shutdown sequence
(`shutdownStepTimeout`) rather than referenced as a literal constant, and
`executeShutdownSequence` re-verifies at run time that the flattened,
in-order list of steps a mode's shutdown actions claim to run exactly matches
the accounted sequence — a mismatch (an omitted or extra step) is a startup
error, not a silent gap in the drain budget.

**Ingest mode** (`runIngest`):

- Reads `RELAY_TOPIC` (default `mlp.relay.deliveries`) and listens on
  `:$PORT` (default `8080`).
- Publishes `relay_build_info{version,role="ingest"}=1`.
- Opens a `pgxpool` against `DATABASE_URL` (default
  `postgres://platform:platform@localhost:5432/platform?sslmode=disable`) and
  pings it; an unreachable database is fatal at startup (event history must
  exist before Kafka publication, so an ingest pod without Postgres cannot
  serve either API route truthfully).
- Builds a `kafka.Writer` keyed with `kafka.Hash{}` (so a tenant always lands
  on one partition, preserving per-tenant ordering), `RequiredAcks:
  kafka.RequireAll`, `AllowAutoTopicCreation: false` (topics come only from
  bootstrap), `BatchTimeout: 10ms`, `WriteTimeout: 10s`.
- Constructs `ingest.New(writer, history.New(pool), topic, log)` and calls
  `server.MarkReady(true)` immediately — safe because `kafka.Writer` connects
  lazily, so an unreachable broker surfaces as a per-request 503 rather than
  blocking startup.
- Serves `server.Routes()` on an `http.Server` with `ReadHeaderTimeout: 5s`.
- Starts a background `metrics.NewLagPoller` against
  `RELAY_CONSUMER_GROUP` (default `relay-deliver`) and the ingest topic, on
  `RELAY_LAG_INTERVAL` (default `5s`, clamped to `[1s, 1m]` — an
  out-of-range or unparseable value logs a warning and falls back to the
  default). This runs from the ingest side, and **every ingest replica runs
  it** (the Deployment runs two): the source comment explains this is
  intentional — a `deliver` pod only knows its own partitions, KEDA moves
  group membership between 1 and 12 members, and per-pod lag series would
  appear, vanish, and disagree across every rebalance. Reading the group's
  committed offsets straight from the broker gives one series per partition
  regardless of consumer count, matching what KEDA itself reads to scale. **Any
  consumer of these series must aggregate with `max`, never `sum`** — summing
  multiplies lag by the replica count (the source comment cites a cluster run
  that showed a peak of 1103 for 600 events produced before this was caught).
- Shutdown sequence (`config.IngestShutdownSequence`, total budget verified as
  **31s** by `config/retry_test.go`'s
  `TestShutdownSequencesDefineOrderAndBudgets`): `ingest-readiness-grace` (3s)
  → `ingest-http-server` (20s = `IngestAcceptanceTimeout` 15s + 5s margin) →
  `resource-close` (5s, bounds the Kafka writer/pool closes together, since
  none of `kafka.Reader.Close`/`kafka.Writer.Close`/`pgxpool.Close` accept a
  context and any can block on a dead broker or database) → `trace-flush`
  (3s). `serveUntilShutdown` (in `cmd/relay/main.go`) specifically waits for
  the HTTP server's graceful shutdown to *finish*, not merely for
  `ListenAndServe` to return `ErrServerClosed` — the source comments and a
  dedicated regression test
  (`TestServeUntilShutdownWaitsForHandlersBeforeReturning`) document this as a
  fixed bug: returning early would let the caller's deferred resource closes
  run underneath a still-in-flight `postEvent` handler that deliberately
  detaches from the request context to finish its Postgres/Kafka work after a
  client disconnects.

**Deliver mode** (`runDeliver`):

- Reads `RELAY_TOPIC` (default `mlp.relay.deliveries`), `RELAY_DLQ_TOPIC`
  (default `mlp.relay.deliveries.dlq`), `RELAY_CONSUMER_GROUP` (default
  `relay-deliver`).
- Publishes `relay_build_info{version,role="deliver"}=1`.
- Opens the same kind of `pgxpool`/`DATABASE_URL` as ingest and pings it
  (fatal on failure — the subscription store is needed for every record).
- Builds a `kafka.NewReader` with `CommitInterval: 0` (synchronous commits, so
  "commit only after every subscriber is done" is enforceable),
  `RebalanceTimeout: 30s` (a Kafka protocol field for `JoinGroup` timing
  during rebalance, unrelated to handler duration — an earlier version of
  this constant's doc comment conflated the two, per the source), 
  `WatchPartitionChanges: true` with `PartitionWatchInterval: 2s` (so a
  consumer that joins before its topic exists still notices new partitions —
  the source comment cites a CI failure this fixed), `MinBytes: 1`,
  `MaxBytes: 10e6`, `MaxWait: 250ms`, `StartOffset: kafka.FirstOffset`.
- Builds a DLQ `kafka.Writer` (`Balancer: kafka.Hash{}`, `RequiredAcks:
  kafka.RequireAll`, `AllowAutoTopicCreation: false`, `BatchBytes:
  delivery.MaxDLQBatchBytes` = 1 MiB, `BatchTimeout: 10ms`).
- Constructs `delivery.NewConsumer(reader, dlq, subscriptions.New(pool),
  delivery.NewDeliverer(schedule, attemptTimeout, interruptedWriteTimeout,
  history.New(pool)), recordDrainTimeout, log)`.
- Runs a separate health `http.Server` on `:$PORT` alongside the consume loop
  (a consumer has no inbound traffic, but Kubernetes still needs liveness and
  readiness).
- Shutdown sequence (`config.DeliverShutdownSequence`, total budget verified
  as **48s**): `deliver-record-drain` (30s = `config.DefaultStallBudget`) →
  `deliver-interrupted-attempt-write` (5s) → `health-server` (5s) →
  `resource-close` (5s) → `trace-flush` (3s).

**Shared HTTP surface:**

| Mode    | Method | Path                          | Notes |
|---------|--------|-------------------------------|-------|
| ingest  | POST   | `/v1/events`                   | Accept an event; see `internal/ingest` below |
| ingest  | GET    | `/v1/events/{id}/attempts`     | Read an event's delivery-attempt history |
| ingest  | GET    | `/metrics`, `/healthz`, `/readyz` | `/readyz` also reports `accepted` count |
| deliver | GET    | `/metrics`, `/healthz`, `/readyz` | `/healthz` is independent of readiness; `/readyz` reports `consumer.Stats()` (`handled`/`delivered`/`dead_lettered`) once ready |

### `cmd/relay-bootstrap`

A one-shot job bounded by a 2-minute (`bootstrapTimeout`) context, cancelled
early on `SIGINT`/`SIGTERM`. Requires every one of these environment
variables (fails fast, one at a time, if any is blank):
`KAFKA_BOOTSTRAP`, `KAFKA_AUTH_MODE`, `AWS_REGION`, `DATABASE_URL`,
`RELAY_SIGNING_SECRET`. Order of work:

1. Open a `kafkatransport.Connection` and wrap it as a `kafka.Client`.
2. Call `bootstrap.EnsureTopics` (see `internal/bootstrap` below); print each
   topic's name and partition count.
3. Open a `pgx.Connect` to `DATABASE_URL` and begin a transaction.
4. Call `bootstrap.InitializeDatabase(tx, signingSecret)`; print the number of
   active subscriptions found.
5. Commit the transaction.

Errors are passed through `safeError`, which redacts `RELAY_SIGNING_SECRET`,
the raw `DATABASE_URL`, and both the raw and URL-encoded database password
from any error text before it reaches stderr — covered by
`TestSafeErrorRemovesDatabaseAndSigningCredentials`. A `context.DeadlineExceeded`
is reported distinctly ("relay bootstrap exceeded 2 minutes") rather than via
the redaction path.

### `cmd/relay-replay`

A CLI with flags `--group` (default from `RELAY_CONSUMER_GROUP` env or
`relay-deliver`), `--topic` (default from `RELAY_TOPIC` env or
`mlp.relay.deliveries`), `--since` (`"earliest"` or an RFC3339 timestamp),
`--wait` (default `30s`, the maximum time to wait for the group to become
inactive). It opens a `kafkatransport.Connection` using `KAFKA_BOOTSTRAP`
(default `localhost:9092`), `KAFKA_AUTH_MODE` (default `none`), `AWS_REGION`,
then:

1. Calls `replay.WaitInactive` (bounded by `--wait`) to confirm the target
   consumer group currently has no active members — Kafka rejects offset
   commits for a group that still has members.
2. Calls `replay.Reset` to compute and commit the new offsets, then prints
   `partition <n> -> offset <o>` for each partition.

## Dependencies

### Internal packages

- **`config`** — resolves retry schedules (`ParseRetrySchedule`, presets
  `"demo"` — reaches the DLQ in 15s across up to 5 attempts — and
  `"standard"`, the published Svix/Standard-Webhooks schedule of 8 attempts
  over 27h35m5s) and defines every shutdown-sequence constant and step used
  above (`DeliverShutdownSequence`, `IngestShutdownSequence`,
  `ShutdownDrainBudget`, `DeliverDrainBudget`, `IngestDrainBudget`). It lives
  outside `internal/` specifically so `k8s/validate` (documented separately;
  see Related) can import it directly and check a Kubernetes manifest's
  `terminationGracePeriodSeconds` against the same arithmetic relay itself
  uses, rather than a copied table that could silently drift.
- **`internal/bootstrap`** — owns the shared Kafka topic topology
  (`//go:embed topics.txt`, parsed by `Topics()`) and the Postgres schema
  (`//go:embed schema.sql`, exposed as `SchemaSQL`). `EnsureTopics` creates
  missing topics (`ReplicationFactor: -1`, i.e. broker default) and then
  polls broker metadata up to 5 times (1s apart) until every topic's
  partition count matches, failing loudly on drift.
  `InitializeDatabase` stages the signing secret transaction-locally via
  `SELECT set_config('mlp.signing_secret', $1, true)` before applying
  `SchemaSQL` (`pgx.QueryExecModeSimpleProtocol`), so the secret is never
  interpolated into the schema text itself — the schema is expected to read
  it back via `current_setting('mlp.signing_secret')`
  (`TestInitializeDatabaseKeepsSecretOutOfSchemaText` asserts both that the
  secret never appears in `SchemaSQL` and that the schema references that
  setting).
- **`internal/delivery`** — the consumer side: `Consumer` (`consumer.go`)
  fetches records one at a time (single-flight; no next fetch until the
  current record is fully handled — the source explicitly calls this a
  head-of-line stall by design, bounded by `DefaultStallBudget`), decodes
  each into an `event.Record`, looks up subscribers via
  `SubscriptionSource.ForTenant`, and fans delivery out **concurrently**
  across every subscriber for one record (one goroutine per subscription, so
  one failing subscriber cannot make delivery to a healthy one wait out its
  whole retry schedule). Records that fail to decode, or whose delivery ends
  in `history.ErrEventNotFound` (event history missing — treated as terminal
  rather than retried, since it cannot repair itself on redelivery), or whose
  retry budget is exhausted, are all written to the DLQ topic
  (`DeadLetter`/`DeadLetterSource` shapes) before the offset is committed;
  every other subscriber failure is instead joined and returned so the
  record is redelivered. `Deliverer` (`deliver.go`) POSTs the event payload
  to one subscriber per attempt, on the configured `RetrySchedule` with equal
  jitter (never below half the delay, per `jittered`), records every attempt
  via `AttemptRecorder.RecordAttempt` (a fresh, un-cancellable context with
  its own `interruptedWriteTimeout` when the record deadline has just
  expired), never follows redirects (`CheckRedirect` returns
  `http.ErrUseLastResponse` — a redirect is operator-unconfigured and is not
  an acknowledgement anyway), and signs each attempt (`sign.go`: `Sign`
  produces the Standard Webhooks `webhook-signature` header, `"v1,"` +
  base64 HMAC-SHA256 over `"{id}.{timestamp}."` + body; `services/sink`
  independently re-implements verification rather than sharing this code, on
  the stated principle that two independent implementations of one spec are
  the only arrangement where agreement means something). External systems:
  Kafka (fetch + DLQ produce), Postgres (via `history`/`subscriptions`), and
  each subscriber's HTTP endpoint.
- **`internal/event`** — defines `Record` (the internal Kafka-log envelope:
  id, tenant, type, raw JSON data, occurred-at, optional idempotency key) and
  `Payload` (exactly the Standard Webhooks `type`+`data` envelope sent to
  subscribers) as deliberately different shapes, so the log's internal
  routing metadata never becomes part of an external contract.
  `EncodeRecord`/`EncodePayload` hand-assemble JSON to preserve `Data` byte
  for byte (`encoding/json` would otherwise compact/re-order a `RawMessage`
  during a surrounding marshal). `Validate` rejects a blank/non-UTF8 tenant
  or type, missing/oversized (`MaxDataBytes` = 256 KiB) data, and any data
  that is not JSON object/array (rejects a bare scalar). `NewID` returns a
  random `evt_`-prefixed 16-byte hex id (random rather than sequential, so an
  id cannot reveal a tenant's event volume).
- **`internal/history`** — `Store` wraps a `*pgxpool.Pool`. `AcceptEvent`
  inserts-or-finds an event row (`ON CONFLICT DO NOTHING`, then a `FOR
  UPDATE`-locked read keyed either by id or by tenant+idempotency key),
  publishes it through a caller-supplied `Publisher` callback only if it
  hasn't already been published, and marks `published_at` only after that
  callback returns nil — so an ambiguous or failed publish can never look
  like a successful deduplication. Acceptance concurrency is bounded by an
  `acceptanceSlots` channel sized to `pool.Config().MaxConns - 1` (minimum
  1), reserving at least one pool connection for attempt-history work while
  a Kafka write holds a transaction connection. `RecordAttempt` appends one
  attempt row per call under a `FOR UPDATE` lock on the event row, with the
  next `attempt_number` computed server-side (`COALESCE(MAX(...),0)+1`) so
  Kafka redelivery appends rather than overwrites. `Attempts` reads an
  event's attempt history ordered by `started_at, id`.
- **`internal/ingest`** — `Server.postEvent` (`POST /v1/events`) bounds the
  request body at `MaxBodyBytes` (`event.MaxDataBytes + 8*1024`, deliberately
  larger than the data cap so an oversized request reports 413 rather than a
  confusing truncated-JSON 400), decodes with
  `DisallowUnknownFields()`, and explicitly rejects a body containing more
  than one JSON value back to back (`dec.More()`) — otherwise a concatenated
  payload would silently publish only the first object. It calls
  `EventStore.AcceptEvent` with a Kafka-publish closure (keyed by
  `rec.Key()`, i.e. tenant id; carries the OTel trace context in Kafka
  headers) and reports `409` on `history.ErrIdempotencyConflict`, `503` on
  any other accept/publish failure, `500` if `event.NewID()` itself fails.
  `GET /v1/events/{id}/attempts` calls `EventStore.Attempts`, reporting `404`
  on `history.ErrEventNotFound`.
- **`internal/kafkatransport`** — `Connection` is the single broker/auth
  configuration shared by every reader, writer, the lag poller, and
  `relay-replay`. `New` validates `KAFKA_BOOTSTRAP` (every broker address
  must parse as host:port) and switches on `KAFKA_AUTH_MODE`:
  `AuthNone` (`"none"`, the zero value) leaves `Dialer`/`Transport` nil so
  kafka-go uses its unauthenticated defaults; `AuthMSKIAM`
  (`"aws_msk_iam"`, requiring `AWS_REGION`) builds a TLS 1.2+ dialer/transport
  using a custom SASL `OAUTHBEARER` mechanism (`msk_iam.go`) that generates a
  fresh, ambient-AWS-credentialed MSK IAM token (via
  `aws-msk-iam-sasl-signer-go`) on every new broker connection, rejecting an
  empty or already-expired token before use.
- **`internal/metrics`** — its own `prometheus.NewRegistry()` (not the
  default global one), registering Go/process collectors plus relay-specific
  series: `relay_build_info`, `relay_ingest_events_total{outcome}`,
  `relay_delivery_attempts_total{status_class}` +
  `relay_delivery_attempt_duration_seconds{status_class}` (a histogram whose
  buckets deliberately extend past the 2s default `RELAY_DELIVERY_TIMEOUT`,
  so "timing out" is distinguishable from "merely slow"),
  `relay_deliveries_total{outcome}`, `relay_dead_letters_total{reason}`,
  `relay_records_consumed_total{partition}`,
  `relay_record_duration_seconds`. `lag.go`'s `LagPoller` (constructed in
  `cmd/relay`'s ingest path — see Interfaces) queries the broker directly for
  a consumer group's committed offsets, partition high/low watermarks, and
  member-assignment coverage, publishing per-partition gauges
  unconditionally but withholding the **total** lag/refresh-timestamp update
  whenever any partition's read is incomplete (`relay_lag_partitions_missing`
  signals that instead) — the source cites this as a deliberate fix for a
  prior defect where a partial read looked identical to lag draining.
- **`internal/replay`** — `WaitInactive` polls `DescribeGroups` until no
  members remain (or the group doesn't exist / is `Empty`/`Dead`).
  `Reset` lists offsets for every current partition of a topic (earliest, or
  the first offset at/after a given timestamp — falling back to the log end
  if the timestamp is after every record) and issues an administrative
  `OffsetCommit` with `GenerationID: -1` (an admin commit from outside any
  current group generation; `0` would instead be rejected as a stale
  generation once the stopped group has moved on).
- **`internal/subscriptions`** — read-only `Store.ForTenant` queries
  `relay_subscriptions` for a tenant's `active` rows, oldest-id first for
  stable delivery order, and calls `ValidateURL` on every row (must parse,
  scheme `http`/`https`, non-empty host) — refusing to deliver rather than
  POST somewhere unintended on a malformed operator-entered row. An unknown
  tenant is not an error; it simply has no subscribers.
- **`internal/telemetry`** — `Init` builds an OTLP/gRPC trace exporter
  against `OTEL_EXPORTER_OTLP_ENDPOINT`, stripping any `http(s)://` prefix
  and re-prepending `passthrough:///` — deliberately bypassing gRPC's own
  DNS-resolver backoff (capped at 120s), which could otherwise leave a
  collector that joins the Docker network after relay starts undiscoverable
  well past the point it becomes healthy. Propagation is `TraceContext`
  only, explicitly with **no Baggage** — the source reasons that forwarding
  caller-supplied baggage would let an ingest client's header cross into
  Kafka headers and out through every signed subscriber request, a trust
  boundary nobody asked relay to open. `RecordError` deliberately does not
  use `span.RecordError` (which would export the raw error text, and
  `*url.Error`/idempotency-conflict messages can carry a subscriber URL or a
  caller-chosen idempotency key) — it records only an `ErrorType`
  classification (`timeout`, `canceled`, `connection_refused`,
  `connection_reset`, `dns`, `http_request`, or `error`) and a fixed status
  description. `KafkaHeaderCarrier` adapts `[]kafka.Header` to the
  `TextMapCarrier` interface for W3C trace-context propagation over Kafka.

### Build and runtime (`Dockerfile`)

Multi-stage build:

1. **Build stage** — `golang:1.27-alpine`. `ADD --checksum=` pins the RDS
   us-east-1 CA trust bundle by SHA-256 so a remote rotation fails the build
   rather than silently changing what's trusted. Copies `go.mod`/`go.sum` and
   runs `go mod download` before copying the rest of the source (cache
   layering). Builds all three binaries — `relay`, `relay-replay`,
   `relay-bootstrap` — with `CGO_ENABLED=0`, `-trimpath`, and
   `-ldflags "-s -w [-X main.version=${VERSION}]"` (only `cmd/relay` sets
   `main.version`; the replay and bootstrap binaries do not read a `version`
   var in this bundle's source). `VERSION` is a build `ARG` (default `dev`).
2. **Runtime stage** — `FROM scratch`. Copies the system CA bundle plus the
   pinned RDS bundle (relay dials both Postgres and Kafka over TLS in the
   MSK/M4 configuration, and scratch ships no root certificates at all), and
   all three built binaries. Sets `USER 65532:65532` (must match the
   Deployment's `securityContext.runAsUser`), `EXPOSE 8080`, `ENTRYPOINT
   ["/relay"]`. No `HEALTHCHECK`: scratch has no shell to run one with;
   `/healthz`/`/readyz` exist for Kubernetes to probe over HTTP instead.

> ⚠️ GAP: how `/relay-replay` and `/relay-bootstrap` are actually invoked in
> a deployed cluster (e.g. as a Kubernetes `Job` command overriding the
> image's `ENTRYPOINT`) is described by the `k8s-validate` corpus doc's
> account of its own test suite, not by any file in this bundle's `##
> Source Files`, so that invocation detail is asserted there rather than
> here.

### External systems

- **Kafka** — bootstrapped topics for the delivery log and its dead-letter
  topic (`internal/bootstrap`); consumed/produced via
  `internal/kafkatransport`, with optional AWS MSK IAM SASL authentication.
- **Postgres** — event and delivery-attempt history (`internal/history`),
  subscription configuration (`internal/subscriptions`), and schema/secret
  bootstrap (`internal/bootstrap`), all via `pgx`/`pgxpool`.
- **Subscriber HTTP endpoints** — operator-configured URLs relay POSTs
  signed event payloads to (`internal/delivery`).
- **An OTLP trace collector** — `internal/telemetry`, reached over gRPC at
  `OTEL_EXPORTER_OTLP_ENDPOINT`.
- **AWS** (conditionally) — ambient credentials for MSK IAM token generation
  when `KAFKA_AUTH_MODE=aws_msk_iam` (`internal/kafkatransport/msk_iam.go`).

## Related

- [`../echo/index.md`](../echo/index.md) — a sibling deployable service in
  this corpus. `internal/metrics/metrics.go`'s package comment explicitly
  contrasts relay's use of the Prometheus client library (needed for
  labelled counters, a latency histogram, and per-partition gauges) with
  `echo`'s deliberately hand-written, dependency-free metrics.
- [`../../validators/k8s-validate/index.md`](../../validators/k8s-validate/index.md)
  — a Go test-only module that validates relay's *deployed* configuration
  against the contracts this service itself defines in code: its
  `graceperiod_test.go` imports `internal/config` directly to check that
  each Deployment's `terminationGracePeriodSeconds` exceeds the shutdown
  budgets described above; its `aws_test.go` and `scaledobject_test.go`
  check the AWS Kustomize overlay, KEDA `ScaledObject` scale ceilings, and
  Pod Identity wiring against `internal/bootstrap/topics.txt` and relay's
  runtime contract; its `dashboard_test.go` checks the Grafana dashboard that
  visualizes the `internal/metrics`/`internal/metrics/lag.go` series
  described above.

> ⚠️ GAP: this bundle's Cross-Reference Context also lists
> `terraform-stacks/bootstrap`, `terraform-stacks/dev`, `terraform-stacks/guardrails`,
> and `tools/smoke` as existing corpus documents, but none of relay's own
> source files in this bundle reference Terraform or the smoke tool directly
> (the `k8s-validate` doc separately describes a Terraform dependency on
> relay's Pod Identity naming and topic contract, in files outside this
> bundle), so no relationship to them is asserted here.

> ⚠️ GAP: several source comments reference project ADRs and issue numbers
> that are not part of this bundle and were not verified —
> `docs/adr/0006-kafka-over-sqs-for-delivery.md` (retry-in-Kafka rationale,
> the rebalance-timeout correction, and long-retry parking as M3 work),
> `docs/adr/0007-keda-lag-autoscaling.md` (cited by the `k8s-validate` doc for
> KEDA scale-ceiling reasoning), `docs/adr/0008-in-cluster-observability-for-the-demo.md`
> (the max-not-sum lag aggregation rule and the dashboard's non-workload
> status), `docs/runbook-k8s.md`, and GitHub issues #21, #69, and #86.
