# Epic 1 Context: Sink Metrics Visibility

<!-- Compiled from planning artifacts. Edit freely. Regenerate with compile-epic-context if planning docs change. -->

## Goal

An operator or developer running `my-local-platform` locally can read `services/sink`'s current lifetime received-delivery count as JSON, instead of parsing Prometheus's plain-text `/metrics` output by eye. Nothing in the repo currently automates this — it's a human-convenience addition, not a fix for an existing automated consumer.

## Stories

- Story 1.1: Add JSON metrics summary endpoint

## Requirements & Constraints

- New read-only route returning `{"received_total": <integer>}` — exactly that one field, nothing else.
- The returned value must equal sink's existing Prometheus `sink_received_total` counter at the same instant — no separate, potentially-drifting counter.
- No authentication or authorization — matches every other route sink currently serves (`/healthz`, `/received`, `/control`); this is a local-first demo/dev service.
- Explicitly out of scope: the `retained` (in-memory ring-buffer) count, any other counter, new env vars/config, and any change to the existing `/metrics` route.
- No Engineering11 platform SDK applies — checked against the central corpus (Node/React/Angular only); this is bespoke Go code and intentionally not an alloy follow-up candidate.

## Technical Decisions

- Read the count from sink's existing `s.receivedTotal` field (an `atomic.Int64`, already the source of truth for the Prometheus counter) — never introduce a second counter.
- Encode the response through sink's existing `writeJSON(w, status, v)` helper — no bespoke encoder path.
- Implement as a method on `*sink` (e.g. `func (s *sink) getMetricsSummary(...)`), consistent with every other data-returning handler on the type (`getReceived`, `metrics`, `getControl`) — not a free function.
- Register the route in the existing `mux.HandleFunc` block inside `services/sink/main.go`'s `main()` — no new file, no new package.
- Stack constraint: Go 1.27.0, stdlib only (`services/sink` has no `go.sum`); this change must not add a third-party dependency.

## Cross-Story Dependencies

None — single story, no dependencies.
