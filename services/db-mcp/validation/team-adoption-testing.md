# Testing the database MCP in a team environment

**Status · Adoption test plan.** Use this plan after your team has selected
the database MCP for a specific workflow. Teams whose approved CLI already
meets their needs can keep using it.
[Choose an access path](../adoption.md#choose-an-access-path)

Qualify each combination of client, identity path, dataset and database
topology you intend to offer. Start with one
non-production target, the team's own deployment and synthetic data with
known answers. Add a target or engineer only after the checks for that
boundary pass.

| Decision | Where to test | Evidence needed |
|---|---|---|
| Can we run our build? | Clean team checkout and disposable local databases | Pinned binary, correct tool discovery, a known read, native denials and cleanup. |
| Can one engineer use this dataset? | Team staging, through the actual client and network | Correct results, native and service-level access boundaries, TLS, audit and recovery. If an application shares the database, compare its workload with and without one MCP reader. |
| Can we share access? | The intended identity provider, executor fleet and database boundaries | Per-engineer attribution and revocation, isolation, misuse response, application impact and capacity within the owners' limits. |
| Do we need more resources or another topology test? | Representative staging for the particular decision | A measured bottleneck, restart requirement, failover promise or storage-cost question. |

## Establish the candidate and the stopping conditions

For a first local run, the [starter download instructions][starter] verify
the tarball and run `make demo` on all three engines. To qualify your team's
build, import the reviewed source and run the checks below.

Choose the full upstream commit your team is reviewing. In a new, empty
team Git repository, set `MCP_REVISION` to that 40-character SHA and run
this Bash block from the repository root. It imports the license, Go module
and fixtures at the paths the binaries use. The temporary clone fetches
file contents on demand. Keep `UPSTREAM_COMMIT`, `go.sum`, team patches
and the eventual deployment artifact digest with your release record.

```bash
(
  set -euo pipefail
  [[ ${MCP_REVISION:?set the reviewed upstream SHA} =~ ^[[:xdigit:]]{40}$ ]]
  src=$(mktemp -d)
  trap 'rm -rf -- "$src"' EXIT
  git clone --depth=1 --filter=blob:none --no-checkout --no-tags \
    https://github.com/lilabrooks/my-local-platform.git "$src"
  git -C "$src" fetch --depth=1 origin "$MCP_REVISION"
  revision=$(git -C "$src" rev-parse 'FETCH_HEAD^{commit}')
  [[ $revision == "$MCP_REVISION" ]]
  git -C "$src" archive "$revision" -- LICENSE services/db-mcp \
    local/docker-compose.db-mcp.yml local/bootstrap/db-mcp | tar -x
  printf '%s\n' "$revision" > UPSTREAM_COMMIT
  printf '\n/local/tmp/\n/bin/\n' >> .gitignore
  git check-ignore -q local/tmp/db-mcp/pg-reader
  git check-ignore -q bin/mlp-db-mcp
)
```

Run the following from the export on macOS or Linux with Bash, the Go
toolchain specified in `services/db-mcp/go.mod`, Docker Compose, `shasum`
and free loopback ports 58432, 58306 and 58017. On Linux the race tests
require cgo and a C compiler. The optional signed rehearsal also uses
OpenSSL, jq, zip, unzip, tar, cmp and Docker support for `linux/amd64`,
including emulation on ARM hosts when needed.

```bash
(
  set -euo pipefail
  export GOWORK=off
  mkdir -p bin
  go -C services/db-mcp test -race -count=1 ./...
  go -C services/db-mcp test -race -count=1 -tags=awspilot \
    -run '^TestCloudWatchPilotAudit$' ./internal/pilot
  CGO_ENABLED=0 go -C services/db-mcp build -trimpath \
    -o ../../bin/mlp-db-mcp ./cmd/mlp-db-mcp
  trap 'go -C services/db-mcp run ./cmd/db-mcp-fixtures -root ../.. down' EXIT
  go -C services/db-mcp run ./cmd/db-mcp-fixtures -root ../.. up
  go -C services/db-mcp test -tags=integration -count=1 -v \
    -run '^TestDemo' ./internal/dbmcp
  go -C services/db-mcp run ./cmd/db-mcp-fixtures -root ../.. down
  trap - EXIT
  root=$(pwd -P)
  project=mlp-db-mcp-$(printf %s "$root" | shasum -a 256 | cut -c1-10)
  label="label=com.docker.compose.project=$project"
  containers=$(docker container ls -aq --filter "$label")
  volumes=$(docker volume ls -q --filter "$label")
  networks=$(docker network ls -q --filter "$label")
  [[ -z $containers && -z $volumes && -z $networks ]]
  for login in pg-owner pg-reader my-owner my-reader mg-owner mg-reader; do
    [[ ! -e local/tmp/db-mcp/$login && ! -L local/tmp/db-mcp/$login ]]
  done
)
```

The integration assertions check 32 ready readings out of 64 on all three
engines, including MongoDB. They also check native access denials. The
checks after teardown require empty inventories under this checkout's
Compose project label and removal of all six generated logins.
These commands replace the upstream Makefile's `db-mcp-test`,
`db-mcp-build`, `db-mcp-up`, `db-mcp-demo` and `db-mcp-down` targets.
For the local signed TLS test, run `bash services/db-mcp/pilot/rehearse.sh`
in place of `make db-mcp-pilot-test`. [Full-checkout showcase background][service]
· [Signed rehearsal][pilot]

Choose the access mode explicitly. Direct stdio trusts the operator's catalog
and labels the local OS user. The signed AWS pilot authenticates two roles
for one private target. MySQL, PostgreSQL and self-hosted MongoDB each
passed in a separate EC2 deployment at `9dafb21`. The native reader checked
64 initial records. After the owner added 131,072, the signed reader
counted 131,136 total and 32 ready. The router denied the observer before
contacting the executor. [Expanded AWS results][expanded-aws]

A team deploying a shared service supplies approved target routing, private network
paths, authoritative engineer identity and grants. Upstream recognizes one
reader role for one target and applies admission limits per process.
Before testing two people with different grants, selective revocation or
per-caller fairness across executors, implement those controls in the
team service. A team can already withdraw the database's native view grant
and test the effect on that database login.
The current catalog admits non-production environment labels. Production
onboarding needs an explicit design and owner decision. [Pilot trust and
results][pilot] · [Deployment qualification][deployment]

Before testing, record the engine/version, account and region, endpoint type,
replica placement, native reader grants, TLS trust, client/model settings,
artifact digest and how to reach the last working version. Assign the
following decisions before starting.

- The dataset owner specifies permitted rows, fields, discoverable names and
  client destinations. The identity/security owner sets the revocation cutoff,
  audit retention, alert recipient and response time.
- The application owner sets acceptable read/write p95, completed throughput
  and recovery time. The database owner sets connection headroom, lock-wait
  budget and any replica-lag limit. Agree on offered traffic, duration and
  what constitutes a missed request before timing it.
- The platform owner records resource, time and spend caps, first useful
  readiness signal, stop deadline and cleanup reserve. Use the team's
  approval for its AWS scope. Rehearse identity and a denial before starting
  a billable database. Stop on unexpected access, wrong readback,
  missing required audit evidence, a breached limit or an unowned resource.
  A quiet sample completes the agreed run. [Application validation][validation]

## Qualify one private target end to end

Use an owner connection to seed known included and excluded rows, an
excluded field and a known populated base object. Give the MCP a separate
native login restricted to the approved view or sanitized collection.
The MCP user can discover approved metadata, read approved data and request
supported query plans. Its tools expose no writes, DDL or grant changes.
Keep setup writes, diagnostics and test migrations on dedicated operator
connections. The application writes and reads back its private counter with
its own application-equivalent login, outside the MCP.

| Check | Exercise in staging | What passes |
|---|---|---|
| Private transport and IAM | Read over verified TLS from the deployed process. Use fresh clients to try an unrelated CA, then the trusted CA with a hostname absent from the certificate that resolves to the same reachable endpoint. Restore the trusted CA and hostname and repeat the read. For signed access, check reader and observer roles, resource policies, cross-account trust and executor access to the reader secret. | The trusted reads return the known answer before and after the two failures. Engineer roles are denied direct secret retrieval and private executor invocation. For an entitled call, the database sees the target's restricted native login. Record which trusted administrators have separate privileges outside that path. |
| Native read-only boundary | Compare the MCP and native reader against the approved projection. Using the native reader, check denial of a populated base object, an excluded database and a harmless write on a disposable object. Check the view owner, filters, roles and grants after a schema change. | Allowed rows and counts agree with the owner’s expected answer. Excluded values never appear. The database itself denies the base read and write. A changed projection or withdrawn native grant takes effect within the agreed interval. Record which configured names remain discoverable. |
| Answer and client fidelity | Exercise discovery, metadata, reads, aggregates, ordering and explain where applicable. Use deterministic ties, exact decimals, a large integer, null/missing fields, a wide row and a benign unsupported or malformed value. | The real client distinguishes a genuine empty match (`truncated: false`), a truncated result and a withheld-value marker. A decode/iteration failure yields a sanitized error without partial rows. Record expected refusals, including MySQL explain on a view-only login. Check a subsequent ordinary read. |
| Result exposure | Send harmless distinct markers through the team's chosen MCP client, transcript store and model path. Verify approved/excluded fields, session separation, data retention, transcript access and any approval required for downstream actions. Inspect database diagnostics as well as MCP audit. | Only the approved markers reach the approved destinations. Database text is treated as data. The dataset owners approve any combined session. Application receipts omit query text and data values, and owners accept the separately observed client and database logging. |
| Limits, errors and cancellation | Exercise an oversized argument/result, permission denial, invalid query, unavailable target, admission refusal, timeout and caller cancellation. Observe the native session or cursor before and after a bounded cancellation and retry. On MySQL test the same-reader control path, including when it is unavailable. | Check the SDK error flag, public code and request ID at the layer that generated them. Measure client return, end of native work, slot release and successful next read separately. Record server memory for wide native rows where that affects the deployment. |
| Rotation and audit recovery | On a warm process rotate the reader secret and CA, try an unreadable replacement, then use a fresh client. Simulate a slow/unavailable audit sink in controlled staging. Correlate each read or denial with its terminal receipt. | New admissions use the intended credentials and trust or fail closed. Record the disposition of in-flight work. Audit failure withholds result data and recovery resumes ordinary reads. Distinguish audit corrections, pre-admission refusals and expected router-only denials from missing evidence. |

When the private trial ends, keep the fresh-session denial with its evidence
and [remove the trial registration, grant and credentials](../adoption.md#close-the-private-trial).

The upstream 50-row and 32 KiB response budgets apply after native data
arrives. The 15 s query deadline covers the MCP read. The application
refuses tool arguments above 64 KiB. An oversize SDK frame can end a
stdio session before a request ID exists. Verify the limits through the
actual client, driver and deployment. Use synthetic malformed values or
a simulated driver error to check the MCP's behavior during a data failure.
Physical database recovery belongs to the database owner's recovery plan.
[Published tools, error codes and audit behavior][access] · [Limits and value
fidelity][limits] · [Views and client handling][views]

If users compare results across engines, seed the same case/accent/trailing-space
variants and timestamps around a daylight-saving transition. Record collation
and session time zone. Compare filter counts, groups and ordered values with
the native reader on each engine. For MySQL, include a projection alias
that shadows a nullable base field, an explicit NULL placement and a small
LIMIT. Check the returned IDs and their order. Both engines refuse an
`ORDER BY` name shared by two different selected expressions. PostgreSQL
names an unaliased `COUNT(*)` output `count`. Pair it with a column aliased
as `count` in each projection order. Expect `refused` on PostgreSQL
and rows ordered by the aliased column on MySQL. [SQL ordering tests][ordering]

Document visible differences in the user contract. For a promised replica
freshness bound, commit a marker through the native application, time its
first appearance through the MCP and record the serving member and observed
lag. The standalone fixtures include a six-row comparison and a MySQL
daylight-saving example you can repeat on your reader.
[Measured local answers][local-semantics] · [Replica follow-up][semantics]

## Verify the selected engine and hosting topology

Exercise each deployed path with its actual version, CA, reader endpoint
and native grants. For signed access, trace the runtime identity from the
client's request to the reader secret and the database connection. For a private
Secrets Manager endpoint, verify effective endpoint policy, private DNS
and the observed endpoint on the secret access event. Check any selected
cross-account trust or customer-managed key. Repeat the identity, network
and target check in each AWS environment. [Deployment criteria][deployment]

| Target or feature | Additional staging evidence |
|---|---|
| AWS-hosted PostgreSQL and MySQL | Verify read-only transactions and the view-only login on the selected writer or replica. Record the serving instance, session settings, statement cancellation and lock waits. Repeat the marker test through the configured replica endpoint where used. |
| Self-hosted MongoDB on AWS | Verify authentication database, certificate names, member discovery, read preference, view projection and `find`-only grants. On a replica set, identify which member actually served the read and check marker freshness through an approved member change. Exercise bounded sorting/grouping with disk use disabled and verify a sanitized refusal or error when the server limit is exceeded. |
| Aurora MySQL | Use an approved view and a distinct native reader. When the cluster has only a primary, the reader endpoint can connect to it. Verify that the same known read succeeds and native writes and base-table reads are denied there. Recheck timeout, cancellation, routing and recovery on the selected Aurora version. [AWS reader endpoints][aurora] |
| Amazon DocumentDB | Record cluster type, engine version, planner, CA, authentication database and read preference. Select a supported view or a separately maintained sanitized collection. Check native denial on underlying data and the MCP's aggregation-backed find/count/distinct, group and explain. Hold access if this topology cannot enforce the required boundary. If Aurora and DocumentDB share an AWS environment, use a separate native reader per target and test target-specific entitlements in both directions with team identities. [AWS API matrix][documentdb] |
| Proxy, failover or billed storage | Where selected, check pool reuse, proxy session pinning, serving backend identity and the cancellation path. During an approved failover measure stale data, errors, recovery and re-established grants. For paid I/O reconcile bounded service-native usage with the billing record. |

## Protect the shared application under load

**Start with a warm comparison.** Fix seed, representative row width,
indexes, query mix, versions, memory, CPUs and storage. Record data/index
bytes and cache settings. Give the native application its own fixed arrival
schedule and spread of keys. Each application write updates a private
counter, and its following read must return that value. Run matched blocks
with application traffic alone, then with a concurrent indexed MCP read,
then with a permitted broad read returning a known small result. Repeat in
reverse order within the predeclared sample. Record how each client was
warmed, whether the working set fits the database and host caches, and
which operations actually overlapped.

Record offered, admitted, completed, refused, missed and retried work by
target and caller, including the quiet caller. Verify each returned count
against its known answer.
Report application read and write p95 from the driver call, pair latency
from scheduled arrival through verified readback, and misses separately.
Also record MCP latency by query shape, native plans and their collection
time, lock waits, CPU, I/O, temporary space, connections and recovery.
Measure the executor's CPU and memory separately. Compare a small fixed
sample against the application's agreed budget.

The upstream 131,072-record warm run used one MCP reader. Every timed
indexed count returned 1 and every timed broad count returned 8,192, as
asserted by the workload. The raw slot records contain the timings.
After the final application write/readback and MCP count passed, the
owner collected one plan per shape on each engine.
Each broad plan showed a full scan. All six broad blocks recorded
zero container block-read bytes. That measurement supports a comparison of
warm scans. Teams supply evidence for their own storage and concurrency.
[Recorded plans and raw slots][largerecord] · [PR #219][large] · [Earlier
burst and retry baseline][baseline]

The expanded AWS pilot timed a station count and a point lookup twice
after native verification. Its CPU-credit and disk samples span bootstrap
and the signed checks. Use your team's application traffic, cache state
and concurrent readers to decide on database CPU or a connection limit.
[AWS timing and sampling windows][expanded-aws]

The export includes the [larger warm workload](../scale/results/2026-11-29/README.md)
and the [64-row application-impact study](2026-11-29-application-impact.md).
The upstream links identify the commits that added those measurements.

**Test migrations on a staging copy.** Time an application update beside a
permitted MCP read, then time the same update once a schema migration is
observed waiting on that read. Observe native session IDs/lock modes, write
latency, verified readback and recovery. Beside the local 750 ms reader,
one application update took 0.609 ms on PostgreSQL and 0.593 ms on MySQL.
Once the migration queued, one update per engine took 738.238 and
748.254 ms, respectively. Its readback started after the update committed.
The remaining reader lifetime affects the wait. The MCP's 15 s deadline
covers the MCP call. Set the migration's lock timeout and the application's
wait budget separately. For long-lived reads, capture the
relevant vacuum, purge, spill or replica-lag signal if it changes the
maintenance decision. [Migration measurements and raw timings][impactrecord]
· [PR #217][impact]

**Increase active readers before changing CPUs.** Verify the two-person
withdrawal checks below and enforce shared caller and per-target limits.
Then keep application arrivals fixed and exercise
a bounded ladder, for example zero, one, two and four simultaneous readers
within connection headroom. Include a quiet entitled user beside a busy
one, an ordinary read on a healthy target beside a slow target, a canceled
request with residual native work, and a finite retry/recovery sample.
Count across all stdio processes or executor instances. Defaults are eight
admitted calls per process and four data connections per target (per server
for MongoDB). Allow headroom for MongoDB monitoring sockets and MySQL's
cancellation connection. Record refusals before and after driver admission.
[Pool and cancellation contract][pool] · [Shared capacity criteria][capacity]

For a 50-engineer rollout, estimate peak overlapping database calls from
active users, think time and client fan-out. Repeat the target mix and
executor count at that offered rate. Approve only the measured level at
which application and quiet-user latency, refusals, recovery and native
connection headroom stay within the owners' thresholds. Record the first
limiting resource if the group has to stay smaller.

Test a larger CPU allocation only if representative concurrent reads
coincide with an application latency/throughput miss and sustained runnable
demand, throttling or other native CPU saturation evidence. Check locks,
I/O and admission first. With a two-CPU baseline, for example, compare two
and four database CPUs. Hold constant the offered load, indexes, memory,
cache state and storage, with database and executor CPU observed separately.
Normalize database CPU time by the sampling window and allocated CPUs.
Averages can hide brief contention. An instance-class change may also change
RAM, I/O bandwidth or burst credits. Keep a larger allocation only if the
application meets the agreed target at an acceptable cost. [Linux CPU
and throttling counters][cpu]

**Test cold reads when recovery or storage matters.** Start with one engine
if a team needs a first-read budget after restart/failover or sees application
latency coincide with storage reads. Use matched, disposable fixtures. Seed
and checkpoint before the cache transition, observe readiness without reading
the target data, then record the first permitted query and its warm repeat.
Give application-only, indexed and broad conditions the same starting state.
Record whether a new client also had to connect, authenticate and load its
secret. Keep first-call latency separate from steady-state p95. Snapshot native
read counters on both sides of each measured block. Examples include
PostgreSQL buffer hits and reads, InnoDB logical requests and buffer-pool
reads, and WiredTiger pages read into cache. Pair them with block-device
or storage-service read bytes/operations and application misses. Other
activity on a shared volume can contribute to those totals. [PostgreSQL
statistics][pgstats] · [MySQL status counters][mysqlstats] · [MongoDB
cache counters][mongostats]

A database restart can preserve OS/VM caches, and InnoDB can
reload buffer-pool pages. Describe which cache layer changed. Use isolated
volumes for this exercise and keep shared host caches intact. If the fixed
sample shows no storage reads, record that outcome and end the run.
[InnoDB restart behavior][innodb] · [WiredTiger cache layers][wiredtiger]

## Prove withdrawal and response before expanding access

1. **Two people and two datasets.** Use distinct, issuer-verified subjects.
   Give both targets the same view name with different known counts. Give
   Alice both targets and Ben only one. Check discovery and direct access
   to known names through every advertised target-scoped tool. A router
   entitlement denial discloses no target details and causes zero downstream
   dispatch or secret lookups. For an entitled request, verify the expected
   dataset or documented tool refusal. Role-session
   names are caller-chosen in the pilot. Validate attribution even when two
   people share an AWS role. Upstream's `TestSignedAdvertisedToolAuthorization`
   counts executor dispatches for every advertised tool. `TestPackagedPilot`
   checks credential lookup for signed SQL or MongoDB reads with the selected fixture.
   For team staging, also exercise a target-scoped tool on an engine that
   cannot serve it and verify the documented refusal. [Signed router tests][tools]
   · [Packaged pilot test][lookup] · [Attribution and revocation][revocation]
2. **Withdraw one grant with sessions still open.** Remove Alice's grant on
   the shared target while the upstream session and pool remain warm. By the
   agreed cutoff, Alice loses discovery and direct reads on that target,
   retains the other target, and Ben can still read the shared target.
   Verify the pre-agreed in-flight policy, the absence of new secret/DB
   work on denied calls, and a fresh-session check. Exercise native
   credential or grant withdrawal separately. [Pool behavior][pool]
3. **Exercise the response path.** Dataset owners choose signals, units
   and windows. Run a quiet control, a bounded sample of cumulative
   permitted reads and a bounded denial burst. Verify alert delivery,
   response time and targeted withdrawal by the named responder. Join
   router and executor receipts by request ID, deduplicate corrections
   and account for withheld results. Counts can reveal information in a
   few bytes. Confirm the ordinary peer keeps access and that responders
   can investigate using approved metadata. [Detection and response][response]

## Record the release decision

In the team's change record, keep the revision/digest, staging topology,
sanitized fixture and commands, expected and observed results, request IDs,
measurement windows, thresholds and dispositions. Record the last known
working deployment, who can disable the affected target or withdraw a grant,
and how that operator verifies an ordinary peer still works. Restore changed
settings and grants, retire temporary credentials, and check both deployment
state and service-native inventories against the pre-test baseline. Reconcile
delayed cloud charges. Keep credentials, raw rows and query values out of
shared evidence.

Approve only the tested identity path, datasets, topology and concurrency.
For a failed or deferred case, name its owner, the restricted rollout scope
and the observable trigger for a retest. On an upgrade, repeat the checks
affected by changed client policy, grants/views, driver, routing or capacity
limits and carry forward dated results for unchanged paths.

[service]: ../README.md#run-the-showcase
[pilot]: ../pilot/README.md
[expanded-aws]: 2026-11-29-expanded-aws-pilot.md
[access]: ../README.md#how-access-works
[pool]: ../README.md#connection-reuse-and-cancellation
[views]: ../README.md#view-grants-and-client-sessions
[limits]: 2026-11-29-request-results.md
[baseline]: ../baseline/results/2026-11-28-pooled/README.md
[validation]: https://github.com/lilabrooks/my-local-platform/blob/a163fca612eb97907679380eeb036de06237fa8d/docs/application-validation.md
[semantics]: https://github.com/lilabrooks/my-local-platform/issues/195
[local-semantics]: 2026-11-29-answer-semantics.md
[deployment]: https://github.com/lilabrooks/my-local-platform/issues/196
[capacity]: https://github.com/lilabrooks/my-local-platform/issues/198
[revocation]: https://github.com/lilabrooks/my-local-platform/issues/205
[response]: https://github.com/lilabrooks/my-local-platform/issues/212
[impact]: https://github.com/lilabrooks/my-local-platform/pull/217
[impactrecord]: https://github.com/lilabrooks/my-local-platform/blob/daa12f3b7544209ec11eda89db6754005e254ad8/services/db-mcp/validation/2026-11-29-application-impact.md
[tools]: ../internal/pilot/router_test.go
[lookup]: ../internal/pilot/packaged_test.go
[starter]: ../README.md#download-the-standalone-starter
[ordering]: ../internal/dbmcp/null_order_demo_test.go
[large]: https://github.com/lilabrooks/my-local-platform/pull/219
[largerecord]: https://github.com/lilabrooks/my-local-platform/blob/c68d1a47013d3bb71a087f2a421641106698694f/services/db-mcp/scale/results/2026-11-29/README.md
[aurora]: https://docs.aws.amazon.com/AmazonRDS/latest/AuroraUserGuide/Aurora.Endpoints.Reader.html
[documentdb]: https://docs.aws.amazon.com/documentdb/latest/devguide/mongo-apis.html
[cpu]: https://docs.kernel.org/admin-guide/cgroup-v2.html#cpu-interface-files
[pgstats]: https://www.postgresql.org/docs/19/monitoring-stats.html
[mysqlstats]: https://dev.mysql.com/doc/refman/26.10/en/server-status-variables.html
[mongostats]: https://www.mongodb.com/docs/manual/reference/command/serverstatus/
[innodb]: https://dev.mysql.com/doc/refman/26.10/en/innodb-preload-buffer-pool.html
[wiredtiger]: https://www.mongodb.com/docs/manual/core/wiredtiger/#memory-use
