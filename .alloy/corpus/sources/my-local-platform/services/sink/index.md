---
title: sink
category: service
tags: [sink, webhook, standard-webhooks, hmac, consumer-lag, autoscaling-demo, go]
related:
  - ../echo/index.md
  - ../../tools/smoke/index.md
  - ../../terraform-stacks/dev/index.md
  - ../../terraform-stacks/bootstrap/index.md
  - ../../terraform-stacks/guardrails/index.md
  - ../../validators/k8s-validate/index.md
last_verified: "2026-09-10"
complexity: medium
source: "my-local-platform:service/sink"
source_ref: "11d4cdebeb643f6bb70ba5b9c006939c6bf797d6"
source_hash: "f858d81a4b93f3f934a7a6fa9ff1fb3628219978f8aee472f701b5cb42fc8b81"
source_contract: "64cd534fc3cdd3360351c0c155fa8e6a766f051993db6ebe1a882980d1575e98"
---

# sink

## Purpose

`sink` is a webhook subscriber that can be told, at runtime, to answer slowly
or to fail. Per its package doc comment (`services/sink/main.go`), it is not
test scaffolding: a subscriber that answers slowly is what creates the
consumer lag that the M2 autoscaling demo scales on, so it is a first-class
component of that demo rather than something to delete afterwards.

Its Standard Webhooks signature verification is implemented independently of
`relay`'s signing and deliberately shares no code with it. The source comment
explains why: if both sides called the same helper, a bug in that helper
would sign and verify consistently and every test would pass — two
independent implementations of one spec is the only arrangement where
agreement between them means something.

It is written against the Go standard library only (per the package
comment), which keeps its container image small and its build fast.

> ⚠️ GAP: the source comment references `services/smoke` (as the caller
> whose polling of `GET /received` motivated the `?limit` query parameter)
> and issue `#23` (as the origin of the retained-vs-total metrics split);
> neither the smoke tool's source nor issue #23 is part of this bundle, so
> those claims are recorded here only as what the `sink` source itself
> states, not independently verified against those other artifacts.

## Interfaces

### Entrypoint (`main.go`)

`main()` builds the server in this order:

1. Reads the listen address from `PORT` (default `8081`, via `envOr`).
2. Reads `RELAY_SIGNING_SECRET` from the environment; if unset, calls
   `log.Fatal` rather than starting unverified — the comment notes that a
   sink which skipped verification would let an unsigned-delivery bug in
   `relay` pass every test. The fatal message points at
   `local/bootstrap/relay-db.sh` as printing the seeded value.
3. Constructs the `sink` struct with that secret and a retain count from
   `SINK_RETAIN` (`parseRetain`, default `defaultRetain` = 10000).
4. Sets the initial artificial latency from `SINK_LATENCY`
   (`parseDurationOr`, default 0).
5. Sets the initial global fail rate from `SINK_FAIL_RATE`
   (`parseFloatOr`, default 0).
6. Registers HTTP routes on a single `http.ServeMux` (see table below).
7. Builds the `http.Server` with `ReadHeaderTimeout: 5s`.
8. Installs a shutdown context via `signal.NotifyContext` for `os.Interrupt`
   and `SIGTERM`.
9. Marks the server ready (`s.ready.Store(true)`) and calls
   `srv.ListenAndServe()`.

On receiving a shutdown signal, a background goroutine (started before step 9)
fails readiness first (`s.ready.Store(false)`, so `GET /readyz` starts
returning 503), sleeps 3 seconds, then calls `srv.Shutdown` with a 10-second
timeout — the same "fail readiness, then wait, then shut down" ordering
`echo` uses, so a load balancer can drain traffic before the process actually
stops accepting connections.

### HTTP routes

| Method | Path            | Handler          | Behavior |
|--------|-----------------|------------------|----------|
| POST   | `/hooks/ok`     | `s.handle(0)`    | Verifies the signature, then always succeeds (status 200) once verified |
| POST   | `/hooks/flaky`  | `s.handle(rate)` | Verifies the signature, then fails at `SINK_FLAKY_FAIL_RATE` (default `1`, i.e. always fails) — deterministic so the dead-letter path is reliable for the smoke check |
| GET    | `/received`     | `s.getReceived`  | Returns retained deliveries as JSON; optional `?limit=N` returns only the newest N |
| DELETE | `/received`     | `s.deleteReceived` | Clears retained deliveries (not the running total) |
| POST   | `/control`      | `s.postControl`  | Adjusts `latency_ms`, `fail_rate`, and arms/releases a request latch, at runtime |
| GET    | `/control`      | `s.getControl`   | Reports current latency, fail rate, and latch state |
| GET    | `/metrics`      | `s.metrics`      | Hand-written Prometheus text exposition |
| GET    | `/healthz`      | inline handler   | Always `200 {"status":"ok"}` |
| GET    | `/readyz`       | inline handler   | `200 {"status":"ready","received":N,"rejected":N}` while ready; `503 {"status":"not ready"}` otherwise |

### Environment variables

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8081` | Listen port |
| `RELAY_SIGNING_SECRET` | (none — required) | HMAC secret used to verify Standard Webhooks signatures; process exits if unset |
| `SINK_RETAIN` | `10000` | Deliveries kept in the ring buffer; negative means unbounded (tests only, per comment); `0` is rejected at startup as almost certainly a typo |
| `SINK_LATENCY` | `0` (parsed as a Go duration string) | Initial artificial delay applied to every verified request before it is answered |
| `SINK_FAIL_RATE` | `0` | Initial global probability (0–1) that any verified request is answered with 500, on top of the per-endpoint rate |
| `SINK_FLAKY_FAIL_RATE` | `1` | Probability (0–1) that `POST /hooks/flaky` specifically fails |

### Signature verification (Standard Webhooks)

`s.verify` requires the `webhook-id`, `webhook-timestamp`, and
`webhook-signature` headers. The timestamp must be within `toleranceWindow`
(5 minutes, either direction) of the current time, rejecting a
correctly-signed but old request as a replay. The expected signature is
`base64(HMAC-SHA256(secret, "{id}.{timestamp}." + body))`; the
`webhook-signature` header may carry multiple space-separated `v1,<sig>`
entries, and any one matching (via `subtle.ConstantTimeCompare`, to avoid
leaking a partial match through timing) is accepted.

### Request handling order (`s.handle`)

For each verified request, in order:

1. Read the body (bounded by `maxBody` = 1 MiB via `http.MaxBytesReader`).
2. Verify the signature; reject with 401 and increment `s.rejects` on failure.
3. Check the per-path latch (`enterLatch`): if the path is armed, park the
   request (holding the connection open) until released or the request
   context is cancelled. This runs after verification (a forged delivery is
   rejected promptly, not parked) and before latency.
4. Apply the configured artificial latency (`s.latency()`).
5. Roll for failure against both the per-endpoint rate and the global
   `SINK_FAIL_RATE`; either can turn the response into a 500.
6. Record the delivery (`s.record`) and write the response.

### Control latch

`setLatch`/`releaseLatch`/`enterLatch`/`leaveLatch` implement a per-path latch:
arming a path (via `POST /control {"latch": "<path>"}`) parks every request to
that path on a channel until `POST /control {"release": "<path>"}` closes it.
Per the source comments, this exists so a verification script can wait for an
observable "request is actually parked" state (`GET /control`'s `held` counts)
rather than racing a wall clock with an injected latency — the comments name
`scripts/verify-duplicate-on-crash.sh`, `scripts/verify-graceful-drain.sh`,
and `scripts/verify-head-of-line.sh` as the callers.

> ⚠️ GAP: those `scripts/verify-*.sh` files are not part of this bundle's
> source files; their existence and use of the latch is recorded here only
> as documented in `main.go`'s comments, not independently verified.

### Delivery retention

`received` is a fixed-size ring buffer (capacity `retain`, from
`SINK_RETAIN`), not a growing slice: once full, `record` overwrites the
oldest entry (`ringNext`) in place rather than appending. `receivedTotal` is a
separate `atomic.Int64` that counts every verified delivery since start and is
unaffected by eviction — it is reset only by `DELETE /received`
(`s.reset()`), so `retained` (ring buffer length) and `total`
(`receivedTotal`) are reported separately by `GET /received` and can
legitimately diverge once eviction starts.

### Metrics (`GET /metrics`)

Hand-rolled Prometheus text exposition (no client library), matching the
style the source comment attributes to `services/echo`:

| Metric | Type | Meaning |
|---|---|---|
| `sink_build_info{version}` | gauge | Always 1; labeled with the running version |
| `sink_deliveries_total{path,status}` | counter | Verified deliveries, by handler path and returned status |
| `sink_received_total` | counter | Verified deliveries since start, across all paths |
| `sink_received_retained` | gauge | Deliveries currently held in memory |
| `sink_retain_limit` | gauge | Configured retain bound (negative = unbounded) |
| `sink_rejected_total` | counter | Deliveries refused for a bad signature or timestamp |
| `sink_latency_ms` | gauge | Currently configured artificial delay |
| `sink_fail_rate` | gauge | Currently configured global fail probability |

## Dependencies

### Build and runtime (`Dockerfile`)

Multi-stage build:

1. **Build stage** — `golang:1.27-alpine`. Copies `go.mod` and runs
   `go mod download` before copying the rest of the source (the comment
   notes `sink` is standard-library only, so there is no `go.sum`), then
   builds with `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X
   main.version=${VERSION}"` to `/out/sink`. `VERSION` is a build `ARG`
   (default `dev`).
2. **Runtime stage** — `FROM scratch`. Copies only the compiled binary,
   labels the image with `org.opencontainers.image.revision`, sets
   `USER 65532:65532`, `EXPOSE 8081`, and `ENTRYPOINT ["/sink"]`. The
   Dockerfile comment explains there is deliberately no container
   `HEALTHCHECK`: `scratch` has no shell or package manager to run one with,
   and `/healthz`/`/readyz` serve that purpose for Kubernetes instead.

### External systems

- **`relay`** — `sink` is the receiving side of webhooks that `relay`
  signs and delivers; the two share the `RELAY_SIGNING_SECRET` value (per
  the `main.go` comment, seeded and printed by
  `local/bootstrap/relay-db.sh`), and their independent Standard Webhooks
  implementations verify each other's correctness on both delivery and
  replay.
- No internal packages: this bundle's rule pack looked for `internal/**/*.go`
  and `config/**/*.go` under `services/sink` and matched none — `sink` is a
  single `main.go` file plus its `Dockerfile`, with no internal package
  structure to document.
- No direct Kafka, Postgres, RabbitMQ, or AWS API usage appears in `main.go`.

## Related

- [`echo`](../echo/index.md) — the other minimal, dependency-free Go service
  in this repo; `sink` follows the same hand-rolled Prometheus metrics style
  and ready/shutdown ordering that `echo`'s source comments describe.
- [`tools/smoke`](../../tools/smoke/index.md) — exercises `sink` directly:
  its `Relay` and `relay-verify ordering` checks poll `sink`'s `GET
  /healthz`, `GET /received`, and drive `POST /control` to reset injected
  latency/failure rates before each run.
- [`terraform-stacks/dev`](../../terraform-stacks/dev/index.md),
  [`terraform-stacks/bootstrap`](../../terraform-stacks/bootstrap/index.md),
  [`terraform-stacks/guardrails`](../../terraform-stacks/guardrails/index.md) —
  the AWS infrastructure stacks this repo's services (including `sink`) can
  be deployed onto.
- [`validators/k8s-validate`](../../validators/k8s-validate/index.md) — the
  Kubernetes-manifest validator that covers this repo's deployed workloads.

> ⚠️ GAP: this bundle's Cross-Reference Context lists the above documents as
> related but does not state the specific nature of each relationship beyond
> what each target document's own content confirms (checked above for
> `echo` and `tools/smoke`); the terraform-stack and validator relationships
> are recorded as general platform cross-references rather than
> code-verified links from `sink`'s own source.
