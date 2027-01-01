---
title: echo
category: service
tags: [echo, http, health-check, kubernetes, deployment-smoke-test, go]
related: []
last_verified: "2026-09-10"
complexity: basic
source: "my-local-platform:service/echo"
source_ref: "91399a275957d6a22f26a53fa15d560622d8c217"
source_hash: "7b0f562cdaf8ad44c79b37f43e8e0a8aed1597ac31af7119600007eaabe6c25b"
source_contract: "64cd534fc3cdd3360351c0c155fa8e6a766f051993db6ebe1a882980d1575e98"
---

# echo

## Purpose

`echo` is a small, dependency-free HTTP service. Per its package doc comment
(`services/echo/main.go`), it exists so ArgoCD has something real from this
repository to deploy rather than a stock upstream image — it is a deployment
smoke-test target, not a business service.

It deliberately uses only the Go standard library, which keeps its container
image small and its build fast. Telemetry (OTel) is intentionally not wired
into the binary: the OTel collector runs in docker-compose on the host, not
in the cluster, and the source comment notes that wiring OTel exporters here
would mean shipping a config that silently fails.

> ⚠️ GAP: the source comment references "ADR 0005" for the telemetry
> decision; ADR 0005's content is not part of this bundle's source files and
> could not be verified.

## Interfaces

### Entrypoint (`main.go`)

`main()` reads its listen address from the `PORT` environment variable
(default `8080`, via `envOr`) and registers the following HTTP routes on a
single `http.ServeMux`, wrapped in a request-counting middleware
(`server.count`):

| Method | Path        | Handler         | Behavior |
|--------|-------------|-----------------|----------|
| GET    | `/healthz`  | `server.healthz`| Always returns `200 {"status":"ok"}` |
| GET    | `/readyz`   | `server.readyz` | `200 {"status":"ready"}` while ready; `503 {"status":"draining"}` once shutdown has begun |
| GET    | `/metrics`  | `server.metrics`| Hand-written Prometheus text exposition (see below) |
| *      | `/`         | `server.root`   | Returns JSON: `service`, `version`, `pod` (hostname), request `path`, and `uptime_s` |

`version` is a package-level `var` set at build time via
`-ldflags "-X main.version=..."` (wired from the Dockerfile's `VERSION` build
arg — see Dependencies).

### Startup and shutdown order

1. Build the mux and wrap it in the request counter.
2. Construct the `http.Server` with `ReadHeaderTimeout: 5s`.
3. Install a signal context for `SIGINT`/`SIGTERM` (`signal.NotifyContext`).
4. Mark the server ready (`s.ready.Store(true)`) and call `ListenAndServe`.
5. On receiving a shutdown signal: fail readiness first (`s.ready.Store(false)`)
   so `/readyz` starts returning 503 and Kubernetes can pull the Service
   endpoint before connections stop being accepted, sleep 3 seconds, then
   call `srv.Shutdown` with a 10-second timeout.

### Metrics

`/metrics` emits two hand-written Prometheus metrics (no client library):
`echo_requests_total` (counter, total HTTP requests received) and
`echo_uptime_seconds` (gauge, seconds since process start).

## Dependencies

### Build and runtime (`Dockerfile`)

Multi-stage build:

1. **Build stage** — `golang:1.27-alpine`. Copies `go.mod` and runs
   `go mod download` before copying the rest of the source, so the module
   cache layer stays cached across source-only edits. Builds with
   `CGO_ENABLED=0` and `-trimpath -ldflags "-s -w -X main.version=${VERSION}"`
   into a static binary at `/out/echo`. `VERSION` is a build `ARG` (default
   `dev`).
2. **Runtime stage** — `FROM scratch` (no shell, no package manager). Copies
   only the compiled binary, sets `USER 65532:65532`, `EXPOSE 8080`, and
   `ENTRYPOINT ["/echo"]`. A comment in the Dockerfile notes the numeric UID
   is expected to match the `runAsUser` in the Kubernetes Deployment's
   `securityContext`.

> ⚠️ GAP: the Kubernetes Deployment manifest that sets `securityContext.runAsUser`
> is not part of this bundle's source files, so the claimed UID match could
> not be verified directly against it.

### External systems

None. `echo` has no internal packages (no `internal/**` or `config/**` files
matched this bundle) and no wiring to Kafka, Postgres, RabbitMQ, or AWS APIs —
consistent with the package doc's "standard library only" statement.

## Related

> ⚠️ GAP: no existing corpus documents were available for cross-referencing
> (bundle Cross-Reference Context was empty). No `related` entries could be
> populated.
