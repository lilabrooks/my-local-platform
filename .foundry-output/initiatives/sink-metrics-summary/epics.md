---
stepsCompleted: [1, 2, 3, 4]
inputDocuments:
  - .foundry-output/initiatives/sink-metrics-summary/prds/prd-my-local-platform-2026-09-10/prd.md
  - .foundry-output/initiatives/sink-metrics-summary/architecture/architecture-my-local-platform-2026-09-10/ARCHITECTURE-SPINE.md
---

# my-local-platform - Epic Breakdown

## Overview

This document provides the complete epic and story breakdown for my-local-platform's sink-metrics-summary initiative, decomposing the requirements from the PRD and Architecture spine into implementable stories.

## Requirements Inventory

### Functional Requirements

FR1: An operator can `GET /metrics/summary` on a running `sink` instance and receive a JSON object reporting the current lifetime received-delivery count (`received_total`). Response is `200 OK`, `Content-Type: application/json`, body exactly `{"received_total": <integer>}`. No authentication or authorization is applied. The returned value must equal the corresponding Prometheus counter in `/metrics` at the same instant.

### NonFunctional Requirements

No dedicated NFRs beyond what FR1's own testable consequences already cover (response format, value correctness, no auth). This is a single read-only route with no performance, security, or scale profile distinct from sink's existing routes.

### Additional Requirements

- AD-1 (Architecture): implementation must read the existing `s.receivedTotal` atomic counter — never introduce a second, parallel counter.
- AD-2 (Architecture): response must go through the existing `writeJSON(w, status, v)` helper, and must be implemented as a method on `*sink` (not a free function), consistent with every other data-returning handler.
- Stack constraint: Go 1.27.0, stdlib only — `services/sink` has no `go.sum`; this change must not introduce a third-party dependency.
- Route registration: added to the existing `mux.HandleFunc` block in `services/sink/main.go`, alongside the other routes — no new file, no new package.
- No starter template applies (brownfield, single-file addition to existing service).
- Out of scope, per PRD: `retained` counter, any other counter, new env vars/config, changes to the existing `/metrics` route.

### UX Design Requirements

Not applicable — no UI, no UX design contract exists or is needed for this feature.

### FR Coverage Map

FR1: Epic 1 - GET /metrics/summary returns {"received_total": <int>}

## Epic List

### Epic 1: Sink Metrics Visibility
An operator can read `sink`'s current received-delivery count as JSON, without parsing Prometheus text by eye.
**FRs covered:** FR1

## Epic 1: Sink Metrics Visibility

An operator can read `sink`'s current received-delivery count as JSON, without parsing Prometheus text by eye.

### Story 1.1: Add JSON metrics summary endpoint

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
