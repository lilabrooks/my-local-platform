# Database MCP architecture

The database MCP is a **read-only** server for Model Context Protocol (MCP)
clients. Engineers can discover approved data in PostgreSQL, MySQL and
self-hosted MongoDB, read it and inspect supported query plans. The database
owner publishes a view containing the rows and fields they choose to share.
The operator uses owner credentials to set up the demo and manage grants.
MCP queries use a separate database login with read permission on the view.

[![The client sends tool calls to the local MCP server on stdin and receives replies on stdout. In the AWS pilot, a local bridge signs HTTPS requests to a Lambda router. A private executor reads the approved view over TLS.](docs/architecture.svg)](docs/architecture.svg)

[Editable draw.io diagram](docs/architecture.drawio)

## How the client talks to the server

In both current stdio modes, an MCP client such as Claude Code starts
`mlp-db-mcp` as a child process using the command and arguments in its
configuration. It writes one JSON-RPC message per line to the server's
standard input (`stdin`) and reads replies from standard output (`stdout`).
These local pipes carry the MCP session without a listening port.
The direct server writes its audit and startup diagnostics to a separate
stream, standard error (`stderr`).
[Client configuration](README.md#connect-an-mcp-client)

The client first discovers the server's capabilities. Depending on the
protocol version, it uses `server/discover` or the `initialize` handshake.
It can then ask `tools/list` for the available tool names and their input
schemas. The client interprets the engineer's question, chooses a tool and
sends its name and arguments in `tools/call`. For example, calling
`list_targets` shows the targets visible to that caller.
[Tool definitions](internal/dbmcp/tools.json) · [Stdio session tests](internal/dbmcp/stdio_test.go)

## Follow a local read

Suppose an engineer asks how many charging-station readings are ready.

1. In direct mode, `--catalog` points to the operator's file mapping each
   target to a database, a reader login and password file, and approved
   views and fields. All clients running with that catalog get the same
   target list. `whoami` labels the session with the local OS account
   running the process. [Demo catalog](demo.toml)
2. For PostgreSQL or MySQL, the client calls `run_sql` on the `readings`
   view. The server checks the target, database, view and fields, then builds
   a parameterized `SELECT` and binds `ready` as the value for `state`. The
   SQL reader has `SELECT` on the view and runs the query in a read-only
   transaction. On MongoDB, `mongo_count` builds an aggregation over the
   approved view. Its native reader role grants only `find` on that view.
3. Each demo database returns **32 ready readings out of 64**. The server
   sends the result as JSON inside an MCP text response on stdout. The AI
   client can use it in its answer and should treat returned database
   values as untrusted data. A request for the underlying `meter_events`
   data comes back on the same pipe with the tool error flag and `refused`.
   In a test that deliberately added a protected base object to the catalog,
   the native reader still got `denied`. [Tool examples](README.md#connect-an-mcp-client) ·
   [View and grant tests](README.md#view-grants-and-client-sessions)

## Follow the signed AWS pilot

With `--aws-url`, the local program acts as a bridge. Tool discovery still
happens over stdio. For a tool call, the bridge uses the engineer's local
AWS credentials to sign an HTTPS request to the router's Lambda function
URL with AWS Signature Version 4 (SigV4). The router checks the
IAM-verified role's grant for the target. The bridge sends the result back
to the client on stdout. The Lambda URL accepts the bridge's signed
`POST /tools/<name>` requests. [Bridge implementation](internal/pilot/client.go)

Lambda runs the router and executor. In the pilot, EC2 hosted just the
disposable database and its synthetic data. For each deployment,
`PILOT_ENGINE` selected MySQL (`mysql`), PostgreSQL (`postgres`) or
self-hosted MongoDB (`mongodb`). A team can keep its database on its
existing host and connect the executor to its approved private endpoint.
[Using an existing AWS database](adoption.md#4-add-shared-access-when-the-team-needs-it)
The private Lambda executor checks the role and target, retrieves the reader
password from Secrets Manager and queries the approved view over verified TLS.
In the signed local rehearsal with test identities, the reader counted 32
ready readings out of 64 on each engine. The router denied the observer on
all three.
[Local signed results](https://github.com/lilabrooks/my-local-platform/blob/3ac4b960c0004fdd76064aae57b6cb8f39472fec/services/db-mcp/validation/2026-11-29-signed-pilot-engines.md)

On November 29, 2026, all three expanded EC2 fixtures passed on `9dafb21`.
On each, the native reader checked 64 starting records. After the owner
loaded the rest, the signed reader counted 131,136 total and 32 ready.
The observer discovered no targets and got `denied` when it named the target.
CloudWatch recorded 12 router requests and seven matching executor reads.
CloudTrail traced the fixture's credential write and the executor's reads
to the intended secret through the private endpoint.
[Expanded AWS results](validation/2026-11-29-expanded-aws-pilot.md) ·
[Pilot runbook](pilot/README.md#three-engine-live-pilot)

## Planned shared Streamable HTTP endpoint

Teams can keep their existing CLI or expose an existing access service
through a thin MCP adapter. For a team that opts into hosting this Go
service, the proposed design has one deployment per participating AWS
environment, with updates owned by the platform team.
[Choose an access path](adoption.md#choose-an-access-path)

For example, engineers using MCP in staging would use the same staging
endpoint.

From a network that can reach the endpoint, an engineer would need only
the HTTPS `/mcp` URL and their team sign-in to connect from Claude Code.
The service would use that engineer's grants to filter target discovery
and authorize each read. Database credentials would stay with the private
executor. An approved hosted AI client could use the same endpoint if its
network can reach it. A short read can return a single JSON response.
[Shared endpoint milestone](https://github.com/lilabrooks/my-local-platform/milestone/8) ·
[MCP Streamable HTTP specification](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http)

The first test uses a real HTTP MCP client and a small local fixture. An
authorized engineer must get a known count. A second engineer without that
grant, and the first engineer after revocation, must receive a denial before
the executor runs. The endpoint would reuse the read-only tools and native
database grants. A separate hosting decision covers the ingress
and compute for the selected environment. Verifying that deployment on AWS
requires its own approval and teardown window.
[Implement and test the endpoint (#231)](https://github.com/lilabrooks/my-local-platform/issues/231) ·
[Choose and qualify an AWS host (#232)](https://github.com/lilabrooks/my-local-platform/issues/232)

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

## Why Go for this MCP

The platform already builds `echo`, `sink`, `relay` and `smoke` in Go.
The MCP has its own Go module and runs through the same CI build, static
checks and race-enabled tests.
[Service CI](https://github.com/lilabrooks/my-local-platform/blob/9dafb21ef837d56be5c87a9de501471beed4ce13/.github/workflows/ci.yml#L22-L84) ·
[Go race detector](https://go.dev/doc/articles/race_detector)

The module pins the MCP SDK and the drivers for all three databases.
The local server and the Lambda executor share the code that validates
tool arguments and limits query results.
[Go dependencies](go.mod) · [Shared read implementation](internal/dbmcp/server.go)

A team can build `mlp-db-mcp` once for each workstation OS and CPU
architecture. The executable includes the Go runtime, so engineers can
run it without installing Go. The same toolchain builds the separate
Linux ARM64 binaries for the Lambda router and executor.
[Go runtime](https://go.dev/doc/faq#runtime) · [Lambda packaging](pilot/package.sh)

Python could run the bridge in a managed Python environment or bundle its
interpreter and dependencies into a standalone executable. Rust could also
produce a native executable. Either choice would add a separate build and
release process for this service alongside the platform's Go services.
[Python's standalone packaging options](https://docs.python.org/3/faq/programming.html#how-can-i-create-a-stand-alone-binary-from-a-python-script) ·
[How Rust builds executables](https://doc.rust-lang.org/book/ch01-02-hello-world.html#compilation-and-execution)

## What teams qualify

A team adopting the MCP supplies its own engineer identities, target grants
and private network paths. Use the [pilot runbook](pilot/README.md) for
the current AWS results. Qualify the team's own endpoint, grants and workload
for each engine. Aurora MySQL and Amazon DocumentDB require separate
compatibility evidence.
[Connect a first private target](adoption.md) ·
[Team adoption testing guide](validation/team-adoption-testing.md)
