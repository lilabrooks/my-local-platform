---
title: Sink metrics summary endpoint
created: "2026-09-10"
updated: "2026-09-10"
status: final
---

# PRD: Sink `/metrics/summary` endpoint

## 0. Document Purpose

This PRD scopes a single small addition to `services/sink` in `my-local-platform`. It builds directly on [brief.md](../../briefs/brief-my-local-platform-2026-09-10/brief.md), which already settled the core decisions (no auth, human-operator audience, `received_total` only after review); this document restates them as testable requirements rather than re-deriving them. Given the size — one route, one field — this PRD skips Key User Journeys (sink has exactly one operator-facing interaction pattern: run a command, read a number) and any Platform/Monetization/Compliance sections that don't apply to an internal demo repo.

## 1. Vision

An operator running `make smoke` or a live demo against `my-local-platform` currently has one way to check how many webhook deliveries `sink` has received: read Prometheus's plain-text `/metrics` output by eye, or write a throwaway parser. `GET /metrics/summary` gives them the same fact as a single JSON number, reachable with `curl | jq` and nothing else running.

## 2. Target User

### 2.1 Jobs To Be Done
- As an operator/developer at the terminal, I want a fast, scriptable way to check sink's received-delivery count, so I don't have to read Prometheus text by eye during a smoke run or demo.

### 2.2 Non-Users (v1)
- Automated tooling: verified during discovery that nothing in the repo (no verify script, no smoke check) currently scrapes `/metrics`. This endpoint is not built to satisfy an existing automated consumer, and none should be assumed to exist until one is actually written against it.

## 3. Glossary

- **received_total** — the lifetime count of webhook deliveries `sink` has accepted, since process start. Same underlying counter `/metrics` already exposes as a Prometheus metric; this endpoint reads the same value, formatted differently.
- **sink** — the webhook-subscriber service documented at `alloy://sources/my-local-platform/services/sink/index.md`; the target of this change.

## 4. Features

### 4.1 JSON metrics summary

**Description:** `services/sink` gains one new read-only route, `GET /metrics/summary`, returning a small JSON object exposing `received_total`. It carries the same trust level as sink's existing routes (`/healthz`, `/received`, `/control`) — no new authentication, since this is a local-first demo/dev service and none of its other routes have any either.

#### FR-1: Read current received-delivery count as JSON

An operator can `GET /metrics/summary` on a running `sink` instance and receive a JSON object reporting the current lifetime received-delivery count.

**Consequences (testable):**
- Response is `200 OK` with `Content-Type: application/json`.
- Response body is exactly `{"received_total": <integer>}` — no other fields.
- The returned integer equals the value of the corresponding Prometheus counter in `/metrics` at the same instant (no separate counter, no drift between the two views of the same state).
- No authentication or authorization check is applied — matches every other route sink currently serves.

**Out of Scope:**
- `retained` (in-memory ring-buffer count) — considered during discovery and dropped; not part of this response. `[NON-GOAL for MVP]`

**Notes:** `[NOTE FOR PM]` If a future story wants `retained` back, or additional counters (e.g. per-status-code breakdown), that's a new FR against this same route — not an implicit extension of FR-1.

## 5. Non-Goals (Explicit)

- Not a replacement for `/metrics` — Prometheus/Grafana scraping is unaffected and unchanged.
- Not historical or time-series data — a single instantaneous snapshot only.
- Not a new configuration surface — no new env vars, no new flags.
- Not authenticated — see FR-1.

## 6. MVP Scope

### 6.1 In Scope
- One new GET route on the existing `sink` HTTP server.
- One field in the response: `received_total`.

### 6.2 Out of Scope for MVP
- `retained` counter (dropped during discovery — see FR-1 Out of Scope).
- Any other counter sink tracks internally.

## 7. Success Metrics

- **Success:** an operator can get `received_total` via `curl` without reading Prometheus text, and the number matches `/metrics` at the same instant. That's the whole bar for a change this size — no funnel or adoption metric applies.

## 8. Open Questions

1. Exact route path (`/metrics/summary` vs. something else) is provisional — confirm against sink's existing route-naming convention (`/healthz`, `/received`, `/control`) at implementation time; architecture/dev may adjust.

## 9. Assumptions Index

- §2.2 — no automated consumer is assumed to exist for this endpoint; verified by search, not inferred.
- §4.1 FR-1 — response shape is exactly one field; if this needs to grow, treat it as a new decision, not scope creep folded into FR-1.

## Platform Capability Map

Checked against the central Engineering11 platform corpus (`@engineering11/alloy@1.7.0`) per the standard PRD discipline. Its categories (`sdks/`, `backend-apis/`, `frontend/`, `microservices/`, `patterns/`) are entirely SDK/wrapper libraries for the Node.js/React/Angular ecosystem — none apply to a standalone Go `net/http` service.

| Feature | Classification | Notes |
|---|---|---|
| FR-1: JSON metrics summary route | **New** | No Engineering11 SDK covers a hand-rolled Go HTTP handler; `sink` is bespoke demo code outside the SDK-composed platform surface. Not an alloy follow-up candidate — this is intentionally out of scope for platform SDK coverage, not a gap in it. |
