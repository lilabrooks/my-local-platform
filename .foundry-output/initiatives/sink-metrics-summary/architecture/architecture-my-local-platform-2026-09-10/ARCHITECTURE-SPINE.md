---
name: 'sink-metrics-summary'
type: architecture-spine
purpose: build-substrate
altitude: feature
paradigm: 'none new — ratifies services/sink existing single-file net/http handler style'
scope: 'services/sink: GET /metrics/summary route (PRD FR-1)'
status: final
created: '2026-09-10'
updated: '2026-09-10'
binds: [FR-1]
sources: ['.foundry-output/initiatives/sink-metrics-summary/prds/prd-my-local-platform-2026-09-10/prd.md']
companions: []
---

# Architecture Spine — sink-metrics-summary

## Design Paradigm

No new paradigm introduced. `services/sink` is a single `main.go`, stdlib-only, one `http.ServeMux` registering every route directly in `main()`. This change adds one more handler to that same mux — it does not create a new layer, package, or entrypoint.

## Invariants & Rules

### AD-1 — Read the existing atomic counter; never introduce a second one

- **Binds:** FR-1
- **Prevents:** a parallel `received_total` counter that drifts from what `/metrics`' `sink_received_total` Prometheus metric reports — exactly the failure the PRD's success criterion rules out ("no drift between the two views of the same state").
- **Rule:** the handler reads `s.receivedTotal.Load()` (the existing `atomic.Int64` field, already the source of truth for `/metrics`' `sink_received_total`). It does not add a new field, a new lock, or a new derivation.

### AD-2 — JSON responses go through the existing `writeJSON` helper `[ADOPTED]`

- **Binds:** FR-1
- **Prevents:** a second response-encoding path with different headers or error handling than the rest of `sink` (`/healthz`, `/received`, `/control` all use it).
- **Rule:** the handler calls `writeJSON(w, http.StatusOK, map[string]any{"received_total": s.receivedTotal.Load()})` — no bespoke `json.NewEncoder` call, no custom `Content-Type` header. Implemented as a method on `*sink` (`func (s *sink) getMetricsSummary(...)`), consistent with every other data-returning handler (`getReceived`, `metrics`, `getControl`) — not a free function reading a package-level variable, which would break that pattern for the next handler added after it.

## E11 SDK Composition

Inherited from the PRD's `## Platform Capability Map` (not re-derived):

| Capability | SDK | Alloy doc | Rationale |
| ----------- | --- | --------- | --------- |
| FR-1: JSON metrics summary route | custom (none applies) | n/a | Central corpus (`@engineering11/alloy@1.7.0`) covers only the Node/React/Angular SDK ecosystem (`sdks/`, `backend-apis/`, `frontend/`); `sink` is a standalone Go `net/http` service outside that surface. |

**Gaps:** none beyond the row above — the whole feature is the gap, already justified.

**Proposed alloy follow-ups:** none. Per the PRD, this is intentionally outside platform SDK coverage, not a coverage hole to close.

## Consistency Conventions

| Concern                                                         | Convention |
| ---------------------------------------------------------------- | ---------- |
| Naming (entities, files, interfaces, events)                     | Response field is `received_total`, matching the PRD verbatim. Route registered as `GET /metrics/summary`, alongside sink's existing `GET /metrics` in the same `mux.HandleFunc` block in `main()`. |
| Data & formats (ids, dates, error shapes, envelopes)              | Flat, single-key JSON object (`{"received_total": <int>}`) — no envelope, matching `/healthz`'s flat shape rather than `/received`'s nested one, because there is exactly one field to report. |
| State & cross-cutting (mutation, errors, logging, config, auth)  | Read-only handler, no mutation, no new lock (the atomic load is already lock-free). No authentication or authorization — matches every other route `sink` serves; this is unchanged from the PRD's explicit non-goal. |

## Stack

| Name              | Version  |
| ----------------- | -------- |
| Go                | 1.27.0 (`services/sink/go.mod`, confirmed against the repo) |
| net/http (stdlib) | — no third-party HTTP framework; `sink` has no `go.sum`, and this change must not add one |

## Structural Seed

No new files. One new handler method and one new `mux.HandleFunc` line inside the existing `services/sink/main.go`:

```text
services/sink/
  main.go   # +1 handler (getMetricsSummary), +1 mux.HandleFunc registration
```

## Capability → Architecture Map

| Capability / Area                     | Lives in                | Governed by  |
| -------------------------------------- | ------------------------ | ------------ |
| FR-1: JSON metrics summary route       | `services/sink/main.go` | AD-1, AD-2   |

## Deferred

- **`retained` counter, or any additional field.** Explicitly out of scope per the PRD (FR-1 "Out of Scope"). Revisit only if a real story asks for it — do not add speculatively.
- **Authentication on this or any sink route.** Deferred indefinitely: `sink` is a local-first demo/dev service; revisit only if `sink` ever handles non-demo data, which is not currently planned.
- **Response versioning.** A single stable field needs no version scheme yet; revisit if the response shape needs to grow or change incompatibly later.
- **Exact route path.** Carried from the PRD's Open Question 1 — `/metrics/summary` is the working name; confirm at implementation (dev may rename without a spine update if the naming convention row above still holds).
