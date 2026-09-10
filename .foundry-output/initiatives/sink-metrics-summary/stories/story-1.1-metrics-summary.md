# Story 1.1: Add JSON metrics summary endpoint

As an operator/developer running my-local-platform locally,
I want to GET /metrics/summary on sink and get back {"received_total": <int>},
So that I can check the delivery count quickly without parsing Prometheus text.

**Depends on:** none

**E11 SDKs touched:** None — bespoke Go net/http handler; the central platform corpus covers only the Node/React/Angular SDK ecosystem (per the PRD's Platform Capability Map and the Architecture's E11 SDK Composition table, both already classified this "custom, no SDK applies").

**Acceptance Criteria:**

**Given** a running sink instance that has received N verified deliveries since start
**When** an operator sends GET /metrics/summary
**Then** the response is 200 OK with Content-Type: application/json
**And** the body is exactly {"received_total": N}

**Given** the same sink instance
**When** /metrics is scraped at the same instant /metrics/summary is called
**Then** the sink_received_total Prometheus counter equals the received_total value returned by /metrics/summary (both read the same underlying counter — AD-1)

**Given** sink requires no authentication on any of its existing routes
**When** GET /metrics/summary is called with no credentials
**Then** the request succeeds — no auth check is applied

**Given** the architecture spine's constraints
**When** the handler is implemented
**Then** it is a method on *sink, uses the existing writeJSON helper, introduces no new counter, no new dependency, and no new file (AD-1, AD-2)

## Context for the implementing agent

- PRD: `../prds/prd-my-local-platform-2026-09-10/prd.md`
- Architecture spine: `../architecture/architecture-my-local-platform-2026-09-10/ARCHITECTURE-SPINE.md`
- Target file: `services/sink/main.go`
- Acceptance command (run by the engine, not the agent): `cd services/sink && go build ./... && go vet ./... && go test ./...`
