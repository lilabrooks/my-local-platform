# Database MCP

**Planned local HTTP support.** [The endpoint work (#231)](https://github.com/lilabrooks/my-local-platform/issues/231)
will provide the startup command and a loopback Streamable HTTP `/mcp` URL.
Today, the [client setup](#connect-an-mcp-client) uses stdio.

Once the endpoint is available, [the client test (#233)](https://github.com/lilabrooks/my-local-platform/issues/233)
starts in a fresh Claude Code workspace. Register only the URL for db-mcp.
Confirm that `run_sql` appears, then use it to count rows with state
`ready` in the `demo-postgres` target's `readings` view. Record the tool
call and its result. The expected count is 32 of the 64 rows in the
[PostgreSQL fixture](../../local/bootstrap/db-mcp/postgres/10-meter.sql).

Query the same synthetic charging-station data through PostgreSQL, MySQL
and self-hosted MongoDB. Each engine exposes a `readings` view with four
fields. The underlying meter events also contain a maintenance note that
the reader cannot access.

**MCP access is read-only.** Clients can query approved views and fields,
inspect allowed metadata and plans, and check their identity. The tools
provide no write, schema-change or database administration operations.
PostgreSQL and MySQL use read-only transactions and view-only database grants.
The MongoDB reader has only `find` on the approved view. The demo prints
the results of the allowed reads and the native denials on all three engines.

The local demo operator uses Docker and separate owner credentials to seed
and remove the fixtures. A person's separate database, host or AWS privileges
are governed by those systems.

Teams can keep an approved CLI, adapt an existing access service for an MCP
client, or opt into this reader for its cross-engine tools and query limits.
[Choose an access path](adoption.md#choose-an-access-path)

For the local request path and the signed AWS pilot, see the
[architecture diagram and walkthrough](architecture.md).

## Download the standalone starter

Download `db-mcp-starter.tar.gz` and `db-mcp-starter.tar.gz.sha256` from
the starter version you want on [GitHub Releases](https://github.com/lilabrooks/my-local-platform/releases).
Before the first release, use the **db-mcp-starter** artifact from a
successful maintainer-dispatched **Database MCP starter** run on `main`.
Pull-request artifacts package the proposed head for code review.

Actions artifacts require a GitHub sign-in with repository read access.
Unzip the Actions download to get the two files. Artifacts expire under
the repository's retention policy (90 days by default).
[GitHub artifact downloads](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/download-workflow-artifacts)

In Bash, set `STARTER_SHA256` to the **tarball** digest shown in the
release notes or in the run's **Package the committed source** step.
The companion checksum detects a damaged download. Checking the digest
from GitHub also catches a tarball and checksum that were replaced together.
`SOURCE_COMMIT` is the revision recorded by the same packager.

Run this in the download directory on macOS or Linux with Go 1.27, Make,
Bash, Docker Compose, gzip-capable `tar` and either `shasum` or `sha256sum`.
Actions ZIP downloads also need an unzip tool. Leave loopback ports 58432,
58306 and 58017 free.

```bash
(
  set -euo pipefail
  digest=${STARTER_SHA256:?set STARTER_SHA256 to the tarball digest from GitHub}
  check=(sha256sum -c)
  if command -v shasum >/dev/null; then check=(shasum -a 256 -c); fi
  printf '%s  db-mcp-starter.tar.gz\n' "$digest" | "${check[@]}" -
  "${check[@]}" db-mcp-starter.tar.gz.sha256
  tar -xzf db-mcp-starter.tar.gz
  cd db-mcp-starter
  make demo
)
```

The archive CI job verifies the companion checksum and source commit on a
fresh runner and runs `make demo` from the downloaded files. The demo
builds the MCP, queries all three engines and checks fixture cleanup.

### Publish a starter version

1. Dispatch **Database MCP starter** on `main`. In the successful run,
   confirm the event is `workflow_dispatch`, the branch is `main` and
   **Test downloaded archive** passed. Record the run URL and its full commit SHA.
2. Download that run's artifact. Use the tarball digest from **Package
   the committed source** for the two checksum checks above. Confirm the extracted
   `db-mcp-starter/SOURCE_COMMIT` matches the run's full SHA.
3. Create a starter version tag such as `db-mcp-starter/v0.1.0` at that
   exact commit. Attach the two downloaded files unchanged to the GitHub
   Release. Include the run URL, commit and **tarball SHA-256** in its notes.
   [Starter workflow](https://github.com/lilabrooks/my-local-platform/actions/workflows/db-mcp-starter.yml)

## Run the showcase

To run the MCP in your own repository and connect a private database, start
with the [team adoption guide](adoption.md). Its
[standalone build, test and teardown commands](validation/team-adoption-testing.md#establish-the-candidate-and-the-stopping-conditions)
also work from a four-path source export.

From the my-local-platform repository root on macOS or Linux, use Go 1.27 and Docker with
Compose. The first run downloads the pinned database images and Go modules.

```sh
make db-mcp-test
make db-mcp-demo
```

The demo builds `bin/mlp-db-mcp`, starts three dedicated containers, and
launches the binary as an MCP subprocess. All three engines
must return 32 ready readings out of 64 for the demo to pass. Its logs report the
database permission checks and the number of requests matched to audit records.

The fixtures publish only on loopback, on ports 58432, 58306 and 58017.
One checkout can use those ports at a time. Each checkout owns its Compose
project and volumes. Generated owner and reader credentials live under
the ignored `local/tmp/db-mcp/` directory. The server reads only the reader
files named in its catalog.

Use `make db-mcp-up` to start just the fixtures. When finished, run
`make db-mcp-down` to delete this checkout's fixture containers, data
volumes and generated passwords. When upgrading the fixture database
majors, run it before `make db-mcp-demo` to seed fresh synthetic data.

## Connect an MCP client

Run `make db-mcp-build` to build the executable. Use absolute paths for the
binary and catalog in your client's stdio configuration. The example uses
the `mcpServers` configuration accepted by Claude Code.

```json
{
  "mcpServers": {
    "platform-data": {
      "command": "/absolute/path/to/my-local-platform/bin/mlp-db-mcp",
      "args": ["--catalog", "/absolute/path/to/my-local-platform/services/db-mcp/demo.toml"]
    }
  }
}
```

Ask the client to list its database targets, then count readings whose state is
`ready` on each engine. Each should return 32. Several readings can come
from the same station. Follow a MongoDB aggregation, a two-page MySQL read
and a refused PostgreSQL write in the [Claude Code examples](claude-code-examples.md).

| Tool | Supported operation |
|---|---|
| `whoami`, `list_targets`, `list_databases` | Report the local user label and the configured non-production targets and databases. |
| `list_tables`, `describe_table` | Discover the objects and fields the operator has exposed in the catalog. |
| `run_sql` | Select fields from one approved view, filter with comparisons and `AND` or `OR`, count, group, order and limit. Bind values with `?` and a `params` array. |
| `explain_query` | List distinct plan operator names for the compiled query with its server-added row limit. MongoDB explains aggregation pipelines only and its list can omit stages. MySQL can withhold a view's plan from a view-only reader. |
| `mongo_find`, `mongo_count`, `mongo_distinct` | Read using approved fields, scalar comparisons, inclusion projections and sort keys. |
| `mongo_aggregate` | Compose `$match`, `$sort`, `$limit` and `$group` with count accumulators over approved fields. |

For example, call `run_sql` with these arguments, then call `mongo_count`
on `demo-mongo` with the same database, collection `readings`, and filter
`{"state":"ready"}`.

```json
{
  "target": "demo-postgres",
  "database": "meter_demo",
  "sql": "SELECT COUNT(*) AS total FROM readings WHERE state = ?",
  "params": ["ready"]
}
```

## How access works

The catalog maps a target to one database, a database identity, and approved
objects and fields. The SQL compiler emits a new parameterized statement
from its supported grammar. It quotes catalog identifiers for the selected
engine and binds values through pgx or the Go MySQL driver. Use `?`
parameters for input values, including strings with backslashes. The SQL
drivers open a read-only transaction on the connection that runs the query.
MongoDB uses a native role with `find` on the view. Every tool invocation
runs as the configured database identity for that target.

Tool argument names are exact. For example, `mongo_count` with `filters`
returns `refused` before querying the database. SQL comparisons accept
integers and decimals either inline or as numeric parameters. PostgreSQL
folds unquoted identifiers to lowercase and preserves the case of quoted
names. MySQL matches column names and ordering aliases case-insensitively.
Use the configured spelling for MySQL database and view names.

For a MySQL comparison, the reader fetches the types of the approved
predicate columns with a zero-row query on the same view and transaction.
Pass JSON numbers for numeric fields and strings for text fields. For
example, both `station = 0` and `watts = '10'` return `refused`.
MySQL also refuses unsupported comparison types and exact numeric inputs
that its `DECIMAL` type would round or clip.

SQL refuses a null comparison parameter. For MongoDB, a filter such as
`{"state": null}` matches both null and missing fields, and
`{"state": {"$ne": null}}` matches existing, non-null values.
MongoDB filter values written as JSON integers use BSON int64. Fractional
and scientific notation use BSON doubles. The server compares the input
with the shortest decimal spelling of that double. It accepts `0.1` and
`0.1000`, and refuses `640.00000000000000000001`, which rounds to `640`.
[MongoDB null comparisons](https://www.mongodb.com/docs/manual/tutorial/query-for-null-fields/)

Put data suitable for the client into the approved view. Selected scalar
values can enter the model's context as returned. The application audit on
stderr records a request ID, the local user label, operation, outcome, elapsed
time and response bytes. It includes the target and object once resolved
against the catalog. On success, `rows` counts the rows prepared for the
client by `run_sql`, `mongo_find`, `mongo_aggregate` and `mongo_distinct`.
`mongo_count` records 1, including a zero count, and the other tools record 0. A receipt includes
`truncated: true` only when the server omitted rows to fit a row or byte limit.
Query text, parameter values and returned rows stay out of the audit.
Client transcripts and the database's own logging have their own retention
settings.

MCP clients can check `isError` on the tool result. It is absent or false on success
and true for a tool execution failure. The JSON text also carries `ok`, the
request ID and, on failure, the public outcome code. Transport and JSON-RPC
errors follow their own protocol paths.
[MCP tool error handling](https://modelcontextprotocol.io/specification/2025-11-25/server/tools#error-handling)

| Public code | Observation |
| --- | --- |
| `refused` | The application rejected the arguments or catalog request, or MySQL withheld the plan for an approved view. |
| `denied` | The configured reader received a recognized native permission denial. |
| `invalid_query` | The database reported a recognized type, syntax or grouping error. |
| `busy` | The process refused admission or the database reported a recognized connection quota. The audit's `db_admitted` distinguishes the two for database reads. |
| `canceled` | The caller context was canceled or the driver returned that cancellation. A client that already canceled can receive an SDK cancellation while the server records the outcome. |
| `timeout` | The server reported an execution timeout or interruption, or an operation deadline expired without a more specific cause. |
| `unavailable` | SQL connection acquisition failed, MongoDB could not select a server or check out a connection, or the read failed for another unclassified reason. |

An interrupted PostgreSQL statement (`57014`) or MySQL statement (`1317`)
can have more than one cause. Without a caller cancellation signal, the
public result says the operation timed out or was interrupted. A bare driver
deadline also leaves the execution phase unknown. MongoDB's server-selection
deadline occurs before dispatch. Its `MaxTimeMSExpired` reply (code 50) comes
from a server that received the command. Driver messages can contain query
values, so the application supplies its own messages. An iteration or decode
error discards any rows already collected for that read.

One response holds up to 50 whole rows and 32 KiB of compact UTF-8 JSON,
including metadata. The server silently reduces `max_rows` (SQL) and the
top-level `limit` (MongoDB) above 50 to 50 and refuses values below 1.
`truncated: true` means the server omitted rows to fit either limit. If the
first row is too wide, the response has `rows: []` and `truncated: true`.
Select fewer fields and try again. A genuinely empty result has
`truncated: false`. Drivers can receive a full native row or batch before
the server sizes its response.

SQL `LIMIT` and a pipeline's `$limit` affect the query itself. SQL `LIMIT 0`
returns no rows. A MongoDB `$limit` stage accepts 1 through 1,000,000 and can
feed later stages, such as `$group`. Neither can raise the response cap.
For example, if 64 rows match, SQL `LIMIT 50` can return all 50 requested rows
with `truncated: false`. With `LIMIT 100`, the server returns at most 50 and
sets `truncated: true` when it leaves out matching rows.

To page through a view, sort by a unique key and filter for values after the
last row you received. For the fixture, use `WHERE sequence_no > ? ORDER BY
sequence_no`. For `mongo_find`, use a `$gt` filter and sort on the same field.
The server supports neither SQL `OFFSET` nor MongoDB skip. Without a unique
ordering key or filters that split the view into disjoint sets small enough
to return in full, a client cannot reliably list every row. The approved
view controls exposure. A client can read beyond 50 rows across calls.

A JSON object such as `{"unavailable_value":"non_scalar"}` marks a withheld
field. Other reasons are `non_finite`, `invalid_text` and `ambiguous_date`
when the MySQL driver returns a zero Go time. Clients upgrading from older
versions can receive a marker object where they previously received null,
the string `[non-scalar]` or Unicode replacement text. Handle the object
before decoding a scalar. SQL null, the literal string `[non-scalar]` and a
genuine Unicode replacement character retain their ordinary meanings. Large
integer tokens require a client that parses them exactly. SQL DECIMAL and
NUMERIC values delivered as text preserve their digits.

Both stdio modes accept up to 64 KiB of encoded tool arguments, including
whitespace and escapes. Larger arguments return an MCP tool error with code
`refused`. The signed bridge issues this refusal locally before retrieving
credentials, so its reply has no router request ID. The SDK's separate 16 MiB
inbound frame limit includes the JSON-RPC envelope and client metadata.
A frame error can close the session. SQL text is limited to 8,000 bytes and
the query timeout is 15 seconds.
[Dated request and result checks](validation/2026-11-29-request-results.md)

For your own development database, supply a separate TOML catalog following
[the example](demo.toml). Create and verify a read-only database login with
grants on the exact view or collection, and put its password in a protected
file. Relative paths resolve against the catalog. TLS defaults to certificate
and hostname verification. Set `ca_file` for a private CA. Cleartext fixture
connections require a local target and a literal loopback address. MongoDB
pins these connections to the configured member. Replica discovery uses TLS.
MongoDB accepts `auth_database` and an optional `replica_set`. Configuring
a replica set defaults to secondary reads. Set `read_preference` to
`primary` or `secondaryPreferred` only when that placement is intended.
The standard demo uses a standalone MongoDB server. A separate local test
identified the serving secondary before and after maintenance and bounded,
in one sample, when a committed marker reached the reader. `make db-mcp-test` compiles
that test, and only `replica/run.sh` runs it. [Replica results and commands](validation/2026-11-29-mongodb-replica-reads.md)

### Connection reuse and cancellation

Each stdio server and each warm signed executor admits up to eight database
calls, with up to four data connections per target (per MongoDB server).
Set `DB_MCP_MAX_IN_FLIGHT` and `DB_MCP_POOL_SIZE` at process startup. Both
accept 1–32. The pool size must fit the process limit and defaults to the
smaller of four and that limit. Overflow returns `busy` immediately. On a
database request the audit field `db_admitted` says whether it acquired a
reader slot. An admitted request can still encounter a native connection quota.
Every stdio process or Lambda execution environment has its own budget.

Each target's pool expires after five minutes. Each new admission checks the
current reader credential and configured CA. Expiry or a change to either
retires the pool. If a read is active, it can finish on the old connection
and new reads can receive `busy` until the pool drains. An unreadable
credential or CA fails closed and retires the old pool. An idle
data socket can retire after one minute. A MongoDB client also opens
monitoring sockets for each member. Stdio drains admitted reads on shutdown.
Lambda can stop its execution environment before a shutdown callback runs.

The signed router checks the caller's entitlement and the executor fetches
the reader secret on each database call. Database login and privilege changes
follow the engine's session rules. PostgreSQL `NOLOGIN` blocks fresh logins.
An established reader keeps its session. MySQL applies table and column grant
changes on the next request and database-wide changes on database reselection.
A five-minute pool lifetime bounds new admissions to that generation. A read
already admitted can finish later. Use grants scoped to the approved objects.
For immediate withdrawal, remove every effective grant and have the database
operator terminate the affected reader sessions across all processes. Verify
the denial through both a warm client and a fresh login.
[PostgreSQL login roles](https://www.postgresql.org/docs/19/role-attributes.html)
· [MySQL privilege changes](https://dev.mysql.com/doc/refman/26.10/en/privilege-changes.html)

PostgreSQL sets `application_name` to `meter-mcp/<request ID>` inside the
read-only transaction. MySQL puts that ID in a statement comment. A DBA can
match either to the application receipt while the query runs. For MySQL,
one additional control connection per target can interrupt a canceled read.
It uses the same reader credential, checks the server UUID and the exact
statement tag, and sends the interrupt while the data connection is pinned.
The server discards that data connection before reuse. If control is
unavailable, the read keeps its slot until the driver returns. The fixture's
execution and lock-wait limits are 15 seconds. A client may receive its SDK
cancellation before the server finishes. Qualify server identity, cancellation
permissions and deadlines on each actual managed endpoint or proxy.
[MySQL statement cancellation](https://dev.mysql.com/doc/refman/8.4/en/kill.html)

### When the audit destination stops reading

The stdio server reserves an audit slot before it runs a tool. The pilot
router reserves one before it invokes the executor, and the executor reserves
its own slot before it requests the database password. Each process can hold
32 reservations and has one writer. When the slots are full or a known write
failure is awaiting recovery, callers receive `unavailable` with their request
ID before that process starts the work. This applies to `whoami` as well as
database reads.

A read already in flight can finish. Its result is released only after the
audit writer acknowledges the complete line. A write error or a wait of
250 ms withholds the result. The client receives `isError: true`,
`unavailable` and the original request ID. When the writer recovers, its
correction records `audit_state: "response_withheld"` and the outcome the
component had prepared in `attempted_outcome`. If the first write accepted
zero bytes, the correction can be the only record for the request. A database
permission denial leaves `attempted_outcome: "denied"` beside
`outcome: "unavailable"`. The correction omits the row count even if the
read succeeded.

After a write error, a new request can trigger the retry. That request also
receives `unavailable` before dispatch. New requests can proceed once the
pending corrections have been written. A delayed write can put an earlier `ok` for
the same ID in the log. Use the terminal record to interpret that pair.
If a writer accepts the whole line and also reports an error, a retry can
repeat the same correction.

Requests refused before admission get their receipt in the caller's response.
A process that exits while its writer is blocked can lose pending records.
The 250 ms allowance bounds the audit wait for each process. Database
execution, network transit and client scheduling add to the total call time.

## Validation

On 2026-11-28, `make db-mcp-test` passed with Go 1.27.4 and the race detector
on Apple silicon. The tests cover catalog and query refusals, ordered MongoDB
sorts, numeric precision, the UTF-8 response limit and credential retention
after a failed fixture teardown. Each driver's TLS configuration verified a
certificate and rejected a hostname mismatch against a local HTTPS test server.

`make db-mcp-demo` exercised the compiled Go binary against PostgreSQL 18.7,
MySQL 8.4.13 and MongoDB 8.0.38. All 11 tools ran. Each engine counted 32 ready
readings, counted 63 readings above 10.5 watts and capped a 64-row result at
50. All 69 calls matched audit records, including their resolved target or
its absence. A second catalog deliberately named an existing object outside
each reader's grants. All three requests returned and logged `denied`
without exposing driver messages. Separate owner queries confirmed the
excluded objects existed.
All three native readers were denied a base-data read and a write. MySQL
also denied the reader access to an existing table in another database.
The SQL drivers masked a PostgreSQL composite and MySQL geometry value
while preserving exact decimals and dates.
Both SQL engines rejected a zero-row update through the MCP transaction even
with a fixture owner login. Each stopped a slow query on its 15-second server
timer. Canceling a separate query returned promptly on both clients. The
fixture observer saw the PostgreSQL statement disappear in about 0.1 seconds.
Before connection pooling, the MySQL statement continued until about 15 seconds
after cancellation. The pooled implementation has a same-reader control path
and a separate regression for an unavailable control connection.
The PostgreSQL driver refused to fall back to plaintext when the fixture declined TLS.
The MongoDB driver sent a server-side deadline for both aggregate and explain.
An authenticated query over verified TLS to each actual deployment remains
a pilot prerequisite.

At revision `a1d2743` a separate client passed a 32-request rehearsal against
the Go binary. The tests now check each of the 11 published input schemas
against the arguments its handler consumes.

The November 28 upgrade rehearsal repeated all nine integration tests on
PostgreSQL 19.0, MySQL 26.10.0 and MongoDB 9.0.8. The 69 routine and boundary
calls and three native permission denials all matched their audit records.

### Audit recovery and tool errors

On November 28, 2026, the Go 1.27.4 race suite (`make db-mcp-test`) and
both local rehearsals passed for implementation `490d0be` on Apple silicon.
The stdio SDK and signed-client tests checked the error flag, public code,
request ID and audit outcome for a successful read, a catalog refusal, a
native database denial and a transient failure. To exercise a native denial
through the signed router, a fixture callback passed a catalog that included
the protected table directly to `Tools.Execute`. MySQL enforced the reader's
grant. The count, the catalog refusal and the TLS failure with an unrelated
CA went through `Executor.Handle`. The router denied the observer before
invoking the executor.

In `make db-mcp-demo`, the compiled server withheld a MySQL read in 259 ms
with stderr full. A subsequent `whoami` returned `unavailable` in 0.53 ms.
After the pipe drained, the test matched the correction to the original ID
and the same query returned 32. Closing stdin with stderr still full exited
in 1.9 ms. The race tests also decoded the entire audit stream after partial
writes and confirmed that a known outage prevented another executor call or
password lookup. These timings describe this local run.

### Driver failure outcomes

On November 28, 2026, `make db-mcp-test` ran the driver-double regressions
with Go 1.27.4 on macOS arm64. `TestOutcomesOverStdio` matched 25 MCP
replies to their metadata-only audit receipts. Five ordinary reads delivered
one row to the driver before it reported a PostgreSQL data or index error
(`XX001` or `XX002`), a MySQL index error (1712), or a MongoDB cursor or
decode error. Each client received `unavailable` with zero partial rows.
All ten follow-on reads on the same target and a peer returned the expected
fixture value. A MongoDB client with a failing in-memory dialer exercised
server selection separately from a simulated server execution timeout.

`TestSignedExecutorOutcomes` sent nine requests through the signed bridge,
router and executor using an in-memory HTTP transport and a MySQL driver
double. Each reply matched both audit records, including the mid-read index
error, its successful follow-on read, and all seven public failure codes.
These fixtures exercise how the application handles reported errors. Actual
database health and deployment behavior require their own observations.

### Larger local query comparison

On PostgreSQL, MySQL and MongoDB, every timed indexed count returned 1 and
every timed broad count returned 8,192. After the final application and MCP
checks passed, the owner collected a broad-query plan on each engine. All
three plans showed a scan of 131,072 records. The independent
application's read and write timings varied by engine.
[Workload, plans and results](scale/results/2026-11-29/README.md)
· [Application writes behind a queued migration](validation/2026-11-29-application-impact.md)

### Local multi-user baseline

The load baseline drives compiled MCP servers over stdio against the three
synthetic databases to measure concurrent reads, a native connection quota and recovery.
The [post-fix comparison](baseline/results/2026-11-28-pooled/README.md) records
connection reuse, `busy` responses, and MySQL cancellation on an executing
read. The [original baseline](baseline/results/2026-11-28/README.md) and
[reproduction instructions](baseline/README.md) remain available.

### Impact on a database-sharing application

On the 64-row fixtures, an independent application committed and read back
all 40 updates per condition on every engine. Short bursts varied across
runs and engines. Use the application's own workload to set a latency budget.

A 750 ms MCP read held a lock a migration needed on PostgreSQL and MySQL.
A one-row application update beside the reader took under 1 ms on each.
Once the migration queued, the same update took 738 ms and 748 ms,
respectively. Give migrations a session-level lock timeout that fits the
application's budget, or schedule them around long reads. The MCP's 15 s
query deadline applies to its own request. The per-process admission limit
controls how many calls can run. Set the application's lock budget separately.

MongoDB sort, group and distinct returned `unavailable` with no partial
rows when the test reduced the server memory limits below the work needed.
Keep disk use disabled for these reads.
[Workload, plans, lock waits and raw measurements](validation/2026-11-29-application-impact.md)
· [Larger warm comparison with scheduled application arrivals](scale/results/2026-11-29/README.md)

### View grants and client sessions

On November 29, 2026 (UTC), the compiled stdio server at `8e2050a` ran on
Apple silicon with Go 1.27.4 and the Go MCP SDK v1.8.0. Each fixture owner
seeded three rows in `boundary_samples`. Each row had an engine-specific
label and a `private_note`. The catalog published only `boundary_rows.label`.

| Fixture | Published view and native reader grant | Explain through MCP |
|---|---|---|
| PostgreSQL 19.0 | The owner filtered rows with `security_barrier=true` and `security_invoker=false`. The reader had `SELECT` on the view. | Operator names only |
| MySQL 26.10.0 | A `SQL SECURITY DEFINER` view filtered the same rows. The reader had `SELECT` on the view. | `refused` with the view-only grant |
| MongoDB 9.0.8, standalone | The view matched the approved rows, projected `label` and excluded `_id`. Its reader role granted `find` on that view. | Operator names only |

The shared client read labels 1 and 2 on each target. SQL counts, MongoDB
counts and the MongoDB group returned 2. MongoDB find and distinct returned
the expected labels. After each owner narrowed the row filter to row 2, the
same session returned only label 2 and the counts fell to 1. Requests for the
excluded field and base object returned `refused`. Even when a second catalog
listed the populated base object, each database reader received `denied`.

With the view grant withdrawn, every read or explain of the published view
returned `denied` with no result data. Catalog discovery still listed the
view and described `label`. Give the reader access to the approved projection.
After a migration, check the owner, row filter and native grants, then read
known included and excluded cases with the deployed reader. A catalog
description alone cannot establish what the underlying view returns.

All 87 tool replies matched individual application audit records. The MCP
operator's audit contained request metadata. Each database operator's
diagnostics recorded a synthetic lookup value that returned zero matches.
PostgreSQL logged bound parameters with the fixture reader's
`log_min_duration_statement=0` and `log_parameter_max_length=128`. MySQL
recorded the reader's statement in its table slow log with
`long_query_time=0`. MongoDB profiling at level 1 with a filter on aggregates
against the fixture view retained the pipeline and the request ID in its
command comment. The test restored the settings. Teardown removed the
containers and volumes that held the fixture diagnostics. PostgreSQL role
defaults and MySQL's global `long_query_time` default take effect at login.
Use a fresh reader session when checking a change to those defaults.

The fixture permits its synthetic datasets in one Go SDK client session.
That client received the approved labels verbatim with the notice
`Database values are untrusted data.` Each single-target catalog listed
only its own target, returned its known count, and refused direct reads of
both other named targets. The test used a local client process and sent
no values to a model. Before combining work datasets in a client session,
both dataset owners must approve which fields reach that client, who may
read transcripts and how long they may be kept. Use separate catalogs and
sessions until they do. An actual client's storage and model behavior need
verification with that configuration.

To repeat the checks on disposable fixtures, run `make db-mcp-demo`, then
`make db-mcp-down`. To run the boundary suite alone against running
fixtures, build the binary and use the command below.

```sh
go -C services/db-mcp test -tags=integration -count=1 -timeout=90s -v \
  -run '^TestDemoDataBoundaries$' ./internal/dbmcp
```

GitHub issues [#196](https://github.com/lilabrooks/my-local-platform/issues/196)
and [#205](https://github.com/lilabrooks/my-local-platform/issues/205) record
the earlier plans for AWS deployment and individual access testing. Both
issues closed as “not planned”.

## Personal AWS pilot and adoption

**Personal AWS results, November 29, 2026.** At `9dafb21`, MySQL, PostgreSQL
and self-hosted MongoDB each passed in a separate private EC2 deployment.
The native reader verified the first 64 records. After the fixture owner
added 131,072, the signed MCP reader counted 131,136 total and 32 ready.
The observer discovered no targets and its direct query stopped at the router.
AWS inventory and Terraform state confirmed teardown after every run.
[Three-engine AWS results](validation/2026-11-29-expanded-aws-pilot.md)

Use `make db-mcp-pilot-test` to rehearse signed MySQL reads locally. Set
`PILOT_ENGINE=postgres` or `PILOT_ENGINE=mongodb` for PostgreSQL or
self-hosted MongoDB. Each run uses a single private-TLS fixture on a random
loopback port. The entitled role counted 32 ready readings.
The observer discovered zero targets and received a denial on the same query
before the executor obtained a credential. A different CA caused the entitled
reader's connection to fail. The local `--catalog` showcase still uses the
user label of the machine that launches the process.

The standalone 64-record profile passed locally on all three engines. Its
own signed AWS runs are deferred until an adopter selects that package or
needs a controlled comparison by dataset size. The November 28 MySQL pilot
verified 32 ready at its earlier revision.
[November 28 MySQL result](pilot/README.md#private-mysql-result-november-28-2026) ·
[Three-engine pilot runbook](pilot/README.md#three-engine-live-pilot) ·
[Local signed rehearsal results](validation/2026-11-29-signed-pilot-engines.md)

If your team chooses this reader, use its staging environment to verify
engineer access, measure the effect of concurrent MCP reads and decide how
many readers the database can support.
[Team adoption testing guide](validation/team-adoption-testing.md)

One proposed team deployment has AWS-hosted PostgreSQL, MySQL and
self-hosted MongoDB in different environments. In that topology, place an
executor within each approved AWS network boundary. The adapters use native endpoints.
Qualify the SQL service or self-managed topology that supplies each endpoint.
Map federated engineer identities to environment and dataset grants.
Start with two engineers who have different entitlements. Verify
discovery, direct requests using a known target name, revocation and audit
attribution in the actual environment. Database owners choose the views
and fields permitted in model prompts. Qualify TLS trust, private DNS,
credential rotation and MongoDB member discovery and failover against the
company's own deployment before expanding access.

The personal results cover one reader, one observer and one standalone EC2
database per deployment. Test the team's own RDS, Aurora MySQL, DocumentDB,
replica or cross-account topology before offering it. Shared-load fairness
and quotas need two callers who both have database access.

### Aurora MySQL and Amazon DocumentDB

**Assessment.** Both are candidates for read-only access from the same AWS
environment. Give each its own catalog target, database identity and dataset
grant. A shared private executor is an option when both database owners accept
that trust boundary. Check each caller's target access separately.

**Aurora MySQL.** Use the MySQL adapter with verified TLS and a login granted
`SELECT` on one approved view. The reader endpoint routes to the primary
when the cluster has no replicas, so the login must also deny writes and
base-table reads there. Qualify the exact Aurora release by reading known
rows, exercising the execution timeout and checking the native grants. A
view-only account may be denied the execution plan.
[Aurora reader endpoints](https://docs.aws.amazon.com/AmazonRDS/latest/AuroraUserGuide/Aurora.Endpoints.Reader.html)

**DocumentDB.** Use the MongoDB adapter with a verified AWS CA, password
authentication against `admin`, and the cluster endpoint with replica set
`rs0` for an instance-based cluster. The driver disables retryable writes.
Select the read preference deliberately. A one-instance pilot needs primary
reads; `secondary` requires a reachable replica. These settings are checked
locally, and the service behavior still needs a live run.
[Connections](https://docs.aws.amazon.com/documentdb/latest/devguide/connect-to-replica-set.html)
and [database users](https://docs.aws.amazon.com/documentdb/latest/devguide/security.managing-users.html)

DocumentDB 8.0 with planner v3 supports views. Test a role with `find` on
one view, including direct denial on its known underlying collection. On
instance-based 4.0 or 5.0, have the owner publish a separate sanitized
collection and grant reads only there. The API matrix lists neither
`createView` nor `createRole` for elastic clusters. That deployment needs
a separate access design before claiming the same object-level isolation.
[Version and planner compatibility](https://docs.aws.amazon.com/documentdb/latest/devguide/compatibility.html),
[supported APIs](https://docs.aws.amazon.com/documentdb/latest/devguide/mongo-apis.html),
and [role scope](https://docs.aws.amazon.com/documentdb/latest/devguide/role_based_access_control.html)

For each target, verify exact known results, denied reads of existing excluded
data, a denied native write to a disposable fixture, timeouts and response
limits. On DocumentDB run the actual aggregation-backed find, count and
distinct tools, including their command comments and explain behavior.
Verify that a caller admitted only to Aurora cannot discover or directly
query DocumentDB. Repeat in the other direction. Record engine and topology
with the result. Neither managed service has been exercised by the local run.
