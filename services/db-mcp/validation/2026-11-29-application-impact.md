# Application latency alongside local database MCP reads

## Measured results

On November 29, 2026, 04:47:32–04:47:41 UTC, the fixed comparison ran on
macOS arm64 with Go 1.27.4. PostgreSQL 19.0, MySQL 26.10.0 and standalone
MongoDB 9.0.8 each had two CPUs and 1 GiB. The Go test took 6.798 seconds.
The measured commit adds the tests and protocol below to the MCP runtime
at `a163fca`. [Measured source](https://github.com/lilabrooks/my-local-platform/commit/c2408b5ae3eb927a5c3bd151deaa97eee6c73871)
· [41 raw JSON records](2026-11-29-application-impact.jsonl)
· [Pinned engine images](../../../local/docker-compose.db-mcp.yml)

### Native application traffic

The application updated its private counter and read it back 40 times per
condition on each engine. In the baseline it ran alone. In the other
condition the MCP issued one read-only query per application write/readback
pair. All 40 paired client intervals overlapped on each engine.

| Engine | Concurrent read-only MCP traffic | Application read latency, p50 / p95 (ms) | Application write latency, p50 / p95 (ms) |
|---|---|---:|---:|
| PostgreSQL | None | 0.225 / 0.296 | 0.629 / 0.946 |
| PostgreSQL | 1 read per pair | 0.285 / 0.389 | 0.828 / 1.194 |
| MySQL | None | 0.232 / 0.352 | 1.115 / 2.102 |
| MySQL | 1 read per pair | 0.262 / 0.372 | 1.293 / 2.119 |
| MongoDB | None | 0.349 / 0.474 | 0.732 / 0.948 |
| MongoDB | 1 read per pair | 0.393 / 1.510 | 0.743 / 2.723 |

The PostgreSQL and MySQL observers each found zero pending application locks
in 114 samples per condition. MongoDB's server-wide collection counters
added zero waits and zero waiting microseconds in both conditions.
MongoDB read p95 rose by 1.036 ms and write p95 by 1.775 ms, the largest
changes across the three engines. Its worst read and write in one paired block took 3.903 ms and
10.339 ms. The counters do not identify a cause for those tails. Accept
this local result with its sample size. A team with a tight application
latency budget should measure its actual query mix and headroom before
selecting a shared limit. [Shared capacity](https://github.com/lilabrooks/my-local-platform/issues/198)

| Engine | Concurrent read-only MCP traffic | Database container CPU (ms) | Container block reads (KiB) | Container block writes (KiB) |
|---|---|---:|---:|---:|
| PostgreSQL | None | 44.254 | 0 | 320 |
| PostgreSQL | 1 read per pair | 66.049 | 0 | 328 |
| MySQL | None | 56.449 | 32 | 432 |
| MySQL | 1 read per pair | 66.340 | 0 | 5,676 |
| MongoDB | None | 41.858 | 0 | 24 |
| MongoDB | 1 read per pair | 305.047 | 0 | 32 |

These are sums for the two blocks in each condition. Each block's
application workload lasted 286–289 ms. Database background work and Docker
health checks share these cgroups. MongoDB's two paired blocks used 259.450
and 45.597 ms of CPU. MySQL's temporary-table counter rose by 16 in the
paired blocks and zero in the controls. Its on-disk temporary-table counter
stayed flat in both. PostgreSQL reported zero change in temporary files and
bytes at the observation boundaries. The data do not attribute physical
writes or CPU to individual reads.

### Migrations and maintenance

| Engine | Migration without MCP traffic (ms) | Migration with one concurrent read-only MCP query (ms) | Observed lock evidence |
|---|---:|---:|---|
| PostgreSQL | 1.686 | 743.387 | The reader blocked DDL in 123 observations spanning at least 741.549 ms. |
| MySQL | 5.102 | 750.147 | The migration's pending metadata lock matched the reader's granted lock in 108 observations spanning at least 739.402 ms. |
| MongoDB | 0.579 | 0.472 | The client intervals overlapped. Collection counters added zero waits and zero waiting microseconds. |

The SQL fixtures held the one-row read for 750 ms to expose the lock.
The figures measure this controlled conflict. PostgreSQL held locks on the
partitioned parent and the low partition. On both SQL engines a separate
application update committed and read back during the held read. PostgreSQL
vacuum's estimated dead rows on the low partition were 0 before, 1 during
and 0 after release and a further vacuum. MySQL's global InnoDB history
list was 113, 114 and 121. The final observation does not establish when
purge caught up. MongoDB's ordinary metadata operation provides one small
sample with no observed wait.

Accept the native SQL DDL conflict for the local fixture. When an adopting
database has a migration deadline, coordinate long reads with that migration
and verify its lock budget there. Per-process reader limits bound admission.
A permitted read can still hold a lock the migration needs.

### Query plans and resource limits

- PostgreSQL pruned the point lookup to a sequential scan of 32 rows in
  the low partition. The ordered range used the high partition's primary
  key in an index-only scan. The nullable sort used a 25 kB top-N heapsort.
  The grouped query used a hash aggregate over both partitions. The exact
  fractional bind `$1::text::numeric` also scanned both.
- MySQL resolved the point lookup before execution. The nullable ordering
  sorted the null test, group key and ID over a 64-row scan. Grouping used
  a temporary table. The owner's plan for the compiled predicate type probe
  on the `ALGORITHM=TEMPTABLE` view reported `Zero rows (Zero limit)`.
  The data query returned the expected ID. The observed temporary-table
  totals justify checking the actual team's schema before choosing an index.
- MongoDB's point lookup on the view examined one index key and one document.
  Sort, group and distinct each examined 64 documents and zero index keys.
  Under the fixture's original 100 MiB settings they returned the expected
  values with disk use disabled. In the separate 64-byte probe each hit
  native error 292. Each MCP call returned the sanitized `unavailable`
  response with no partial rows. The test verified restoration of all three
  server parameters and successful ordinary sort, group and distinct calls.
  Keep the current no-spill behavior for the local scope.

All 147 tool replies matched individual audit receipts (47 each for
PostgreSQL and MySQL, and 53 for MongoDB). Each engine still had the original
64 demo rows after the impact test. The fixture observers found zero impact
tables or views, and zero residual MySQL or MongoDB view grants. The
race-enabled impact suite and the full three-engine demo passed in separate
validation runs. Teardown left zero project containers, networks and volumes
and removed all six generated logins. AWS deployment qualification belongs
to [#196](https://github.com/lilabrooks/my-local-platform/issues/196).

## Workload and stop conditions

Use the checkout's disposable PostgreSQL, MySQL and standalone MongoDB
fixtures. Each database gets 64 synthetic rows with an indexed integer key,
a numeric reading, a nullable group key and a private application counter.
PostgreSQL splits the keys evenly across two range partitions. MySQL also
exposes a fixture view with `ALGORITHM=TEMPTABLE`. The MCP reader gets its
ordinary view grant. A separate native connection uses the fixture owner
login to increment the private counter on key 17 in autocommit and then
read it back. The test verifies every committed value.

Warm the application's connection and all five MCP query shapes once.
Keep the resulting warm caches. Run four blocks in the fixed order
application alone, with MCP reads, with MCP reads, application alone.
Reset the counter before each block. Offer 20 write/readback pairs at 15 ms
intervals from the block start. Each paired round also offers one compiled
stdio MCP read. Join it before the next round and check its answer. Record
actual overlap between client call intervals. This observation cannot time
overlap inside the database. Pool the two blocks per condition for 40 read
and 40 write samples and calculate nearest-rank p50 and p95 from the raw
microseconds.

The reads cycle through a point lookup, nullable sort, grouped count and
fractional predicate. The fifth read uses a second PostgreSQL partition, a
materialized MySQL view or MongoDB distinct. An independent SQL connection
samples pending application locks every 5 ms. Shorter waits may fall between
samples. MongoDB supplies cumulative collection-lock wait counts and time
across the server. With `MLP_IMPACT_CGROUP=1`, the test samples cgroup v2 CPU
and block I/O for each complete database container at the edges of each
block. These deltas include the fixture health checks and measurement work.

The owner runs these checks after the timed workload.

- Collect owner-side plans for the compiled queries, including the zero-row
  MySQL type probe. Record PostgreSQL partition selection and locks.
- Time the same SQL column addition alone and with a reader observed inside
  a one-row fixture view with a 750 ms delay. Sample the specific reader
  and migration lock relationship. While that read is active, commit and
  verify a private counter update, then observe PostgreSQL vacuum or MySQL
  purge history. On MongoDB, run the same collection metadata operation alone
  and alongside a grouped read and record the native lock-counter deltas.
- Check MongoDB sort, group and distinct with disk use disabled. Only this
  separate probe lowers three memory settings to 64 bytes on the disposable
  server. Compare native and public outcomes, restore and read back the
  original settings, and repeat the ordinary reads.

Each application block has a five-second deadline. The SQL maintenance
and migration sequence has ten seconds. Stop on a deadline, wrong readback,
unexpected tool result, unmatched audit receipt or failed restoration.
The fixed sample ends after the four blocks even when every lock sample is
quiet. It supplies a local comparison at this workload. The adopting
database owner sets the acceptable effect on their own application.

## Reproduce

Start with free fixture ports and fresh volumes. Run from the repository
root on a Docker host with cgroup v2 for the resource counters.

```bash
make db-mcp-build db-mcp-up
project="mlp-db-mcp-$(pwd -P | tr -d '\n' | shasum -a 256 | cut -c1-10)"
for engine in postgres mysql mongo; do
  docker update --cpus 2 --memory 1g --memory-swap 1g "$project-$engine-1"
  docker inspect --format '{{.Name}} {{.HostConfig.NanoCpus}} {{.HostConfig.Memory}}' \
    "$project-$engine-1"
done
MLP_IMPACT_CGROUP=1 go -C services/db-mcp test -tags=integration -count=1 \
  -timeout=90s -v -run '^TestDemoApplicationImpact$' ./internal/dbmcp
make db-mcp-down
```

The test prints one JSON object on each `IMPACT` line. The ordinary
`make db-mcp-demo` runs the same behavioral checks with container counters
disabled by default.
