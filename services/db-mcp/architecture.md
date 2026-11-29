# Database MCP architecture

The database MCP is a **read-only** server for Model Context Protocol (MCP)
clients. Engineers can discover approved data in PostgreSQL, MySQL and
self-hosted MongoDB, read it and inspect supported query plans. The database
owner publishes a view containing the rows and fields they choose to share.
The operator uses owner credentials to set up the demo and manage grants.
MCP queries use a separate database login with read permission on the view.

[![The local MCP reads approved database views. In the AWS pilot, a Lambda router checks the caller's IAM role before a private executor reads the selected database on EC2 over TLS.](docs/architecture.svg)](docs/architecture.svg)

[Editable draw.io diagram](docs/architecture.drawio)

## Follow a local read

Suppose an engineer asks how many charging-station readings are ready.

1. The client starts `mlp-db-mcp --catalog` with the path to the operator's
   catalog and talks to it over standard input and output (stdio). The
   catalog maps a target name to a database, a reader login and password
   file, and the views and fields the client can see. `whoami` reports the
   local OS account running the process. [Demo catalog](demo.toml)
2. For PostgreSQL or MySQL, the client calls `run_sql` on the `readings`
   view. The server checks the target, database, view and fields, then builds
   a parameterized `SELECT` and binds `ready` as the value for `state`. The
   SQL reader has `SELECT` on the view and runs the query in a read-only
   transaction. On MongoDB, `mongo_count` builds an aggregation over the
   approved view. Its native reader role grants only `find` on that view.
3. Each demo database returns **32 ready readings out of 64**. If the client
   asks for the underlying `meter_events` data, the catalog check returns
   `refused` before the database query. In a test that deliberately added
   a protected base object to the catalog, the native reader still got
   `denied`. [Tool examples](README.md#connect-an-mcp-client) ·
   [View and grant tests](README.md#view-grants-and-client-sessions)

## Follow the signed AWS pilot

With `--aws-url`, the client still speaks stdio to the local program. The
program signs an HTTPS request to a Lambda function URL. AWS IAM
authenticates the request. The router uses the verified role identity to
decide whether that caller can use the requested target.

Each deployment runs one database on private EC2. `PILOT_ENGINE` selects
MySQL (`mysql`), PostgreSQL (`postgres`) or self-hosted MongoDB (`mongodb`).
The private Lambda executor checks the role and target, retrieves the reader
password from Secrets Manager and queries the approved view over verified TLS.
In the signed local rehearsal with test identities, the reader counted 32
ready readings out of 64 on each engine. The router denied the observer on
all three.
[Local signed results](https://github.com/lilabrooks/my-local-platform/blob/3ac4b960c0004fdd76064aae57b6cb8f39472fec/services/db-mcp/validation/2026-11-29-signed-pilot-engines.md)

On November 28, 2026, the reader counted 32 on `pilot-mysql` in the personal
AWS account. The observer saw an empty target list and received `denied` when it
named that target. CloudWatch linked the allowed query across both functions
by request ID. On November 29, fresh AWS receipts from one reviewed commit
were still pending for all three engines, including MySQL.
[November 28 MySQL result](pilot/README.md#private-mysql-result-november-28-2026)
· [Three-engine pilot criteria](https://github.com/lilabrooks/my-local-platform/blob/3ac4b960c0004fdd76064aae57b6cb8f39472fec/services/db-mcp/pilot/README.md#three-engine-live-pilot)

## Hardening and security checks

- **Reader permissions.** All three local engines denied a base-data read
  and a write issued directly with the reader login.
  A separate signed-router test exercised every advertised tool. The observer
  could identify itself and list its empty set of targets. Every tool call
  naming a target was denied before it reached the executor.
  [Native grant checks](README.md#validation) · [Router tests](internal/pilot/router_test.go)
- **Request and result limits.** Both modes cap encoded tool arguments at
  64 KiB. Queries have a 15-second deadline and return up to 50 rows.
  The 32 KiB limit applies to the encoded tool result after the driver
  receives data. Local tests rejected oversized arguments and flagged
  truncation when the first row was too wide. The service discarded partial
  results after simulated database errors.
  [Limit tests](validation/2026-11-29-request-results.md) ·
  [Driver failure tests](README.md#driver-failure-outcomes)
- **Audit failures.** The local audit records the request ID, caller,
  operation and outcome on standard error. It omits query text, parameters
  and returned values. When a test filled the audit pipe, the server withheld
  the rows and returned `unavailable`. After the pipe drained, the audit
  correction carried the original request ID and a new read returned 32.
  [Audit recovery test](README.md#audit-recovery-and-tool-errors)

## Performance on the local fixtures

- **Connection reuse and cancellation.** The default per-process limit is
  eight active database calls. A target has up to four pooled data
  connections by default, per server for MongoDB. During an eight-call
  burst against one target, each engine admitted four reads and returned
  `busy` for four. In a separate MySQL test, the database stopped two
  canceled reads and a third read returned 32.
  [Three-engine baseline and cancellation tests](baseline/results/2026-11-28-pooled/README.md)
- **Application writes during a migration.** On 64-row fixtures, an
  independent application updated a counter and read it back, both alone
  and alongside read-only MCP traffic. In a separate lock test, its update
  took about 0.6 ms beside a 750 ms MCP read. Once a migration queued behind
  the read, the update took 738 ms on PostgreSQL and 748 ms on MySQL.
  Migrations and application writes need their own wait limits.
  [Application measurements and lock evidence](validation/2026-11-29-application-impact.md)
- **Larger reads.** On 131,072 warm records per engine, an indexed count
  returned one match and a broad count returned 8,192. Plans collected after
  the timed work showed full scans for the broad counts, and the broad-count
  blocks used more database-container CPU. The study used one MCP reader.
  Cold caches, many concurrent readers and CPU sizing need measurements with
  the team's own workload. [Warm workload and results](scale/results/2026-11-29/README.md)

## What teams qualify

A team adopting the MCP supplies its own engineer identities, target grants
and private network paths. Use the [pilot runbook](pilot/README.md) for
the current AWS results. Qualify the team's own endpoint, grants and workload
for each engine. Aurora MySQL and Amazon DocumentDB require separate
compatibility evidence.
[Connect a first private target](adoption.md) ·
[Team adoption testing guide](validation/team-adoption-testing.md)
