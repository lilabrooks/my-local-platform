---
title: Sink metrics summary endpoint
status: draft
created: "2026-09-10"
updated: "2026-09-10"
---

# Product Brief: Sink `/metrics/summary` endpoint

## The Problem

`services/sink` exposes `/metrics` in Prometheus's plain-text exposition
format — correct for Grafana to scrape, but awkward for a person to read at a
glance: getting one number out means reading text by eye or writing a
throwaway parser. Today, **nothing in the repo actually does that** — no
verify script, no smoke check, nothing scrapes `/metrics` as text. So this is
not fixing an existing automation pain point; it's a convenience for a human
operator running `make smoke` or a live demo who wants a fast `curl | jq`
answer instead of reading Prometheus text.

## The Solution

A `GET /metrics/summary` endpoint on `services/sink` returning a small JSON
object with the one counter a person actually cares about at a glance:

```json
{ "received_total": 42 }
```

- `received_total` — lifetime count of webhook deliveries received, ever.

(`retained` — the in-memory ring-buffer count, bounded by `SINK_RETAIN` —
was considered and dropped: out of scope for this endpoint.)

Same trust level as sink's existing routes (`/healthz`, `/received`,
`/control`) — no new auth. This is a local-first demo/dev service; adding
auth here would be inventing a concern the rest of the service doesn't have.

## Who This Serves

An operator or developer at the terminal during `make smoke` or a live demo,
who wants a fast sanity check on sink's state without parsing Prometheus text
by eye.

## Success Criteria

- `curl localhost:<port>/metrics/summary` returns valid JSON with
  `received_total` under normal load, with no dependency on a
  Prometheus/Grafana stack being up.
- The value agrees with what `/metrics`' Prometheus counter reports at the
  same instant (no drift between the two views of the same state).

## Scope

**In:** one new read-only GET route, JSON response with `received_total`.

**Out:** no new auth, no historical/time-series data (that's what
Prometheus/Grafana are for), no new env vars or configuration, no change to
the existing `/metrics` Prometheus route.
