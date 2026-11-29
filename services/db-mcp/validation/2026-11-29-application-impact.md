# Application latency alongside local database MCP reads

## Measured results

On November 29, 2026, 15:35:26–15:35:36 UTC, the comparison ran on macOS
arm64 with Go 1.27.4. PostgreSQL 19.0, MySQL 26.10.0 and standalone
MongoDB 9.0.8 each had two CPUs and 1 GiB. The Go package reported 6.932
seconds. This revision adds a queued application update to the earlier
comparison. Both use the MCP runtime at `a163fca`.
[Measured source](https://github.com/lilabrooks/my-local-platform/commit/5b54b634b851558c10c741a90815efd7af232b94)
· [43 raw JSON records](2026-11-29-application-impact.jsonl)
· [Pinned engine images](../../../local/docker-compose.db-mcp.yml)

### Native application traffic

The application updated its private counter and read it back 40 times per
condition on each engine. In the baseline it ran alone. In the other
condition the MCP issued one read-only query per application write/readback
pair. All 40 paired client intervals overlapped on each engine.

| Engine | Concurrent read-only MCP traffic | Application read latency, p50 / p95 (ms) | Application write latency, p50 / p95 (ms) |
|---|---|---:|---:|
| PostgreSQL | None | 0.229 / 0.428 | 0.683 / 1.149 |
| PostgreSQL | 1 read per pair | 0.293 / 0.491 | 0.869 / 1.463 |
| MySQL | None | 0.211 / 0.307 | 1.104 / 2.262 |
| MySQL | 1 read per pair | 0.268 / 0.412 | 1.441 / 2.443 |
| MongoDB | None | 0.302 / 0.426 | 0.570 / 0.790 |
| MongoDB | 1 read per pair | 0.354 / 0.574 | 0.747 / 1.249 |

PostgreSQL and MySQL each reported zero pending application locks in 114
samples per condition. MongoDB's server-wide collection counters added zero
waits and zero waiting microseconds in both conditions. All 240 application
pairs completed. No round overran the next slot. Maximum start lag, including
timer wake-up, was 1.059 ms. The slowest write in this run took 5.242 ms
in a MySQL control block.
The median application write rose by 0.186 ms on PostgreSQL, 0.337 ms
on MySQL and 0.177 ms on MongoDB alongside the reader in this sample.

The earlier capped run recorded a 10.339 ms MongoDB write in paired block 3.
On the uncapped Linux CI runner, MySQL recorded a 31.944 ms write in that
block and its write p95 rose from 1.126 to 8.113 ms. A fixed block order
puts a transient at the same time after setup in the same condition. These
samples establish neither its cause nor a ranking of engines. Accept the
completed work at this local load. Measure the intended application's latency
budget before choosing a shared limit.
[Earlier local observations](https://github.com/lilabrooks/my-local-platform/blob/3bfaf12b5e09e02d8f7f812d2ea8d69508d7df20/services/db-mcp/validation/2026-11-29-application-impact.jsonl)
· [CI comparison](https://github.com/lilabrooks/my-local-platform/actions/runs/46226627907/job/141233039616)
· [Shared capacity](https://github.com/lilabrooks/my-local-platform/issues/198)

| Engine | Concurrent read-only MCP traffic | Database container CPU (ms) | Container block reads (KiB) | Container block writes (KiB) |
|---|---|---:|---:|---:|
| PostgreSQL | None | 65.110 | 0 | 320 |
| PostgreSQL | 1 read per pair | 53.870 | 0 | 328 |
| MySQL | None | 67.866 | 628 | 428 |
| MySQL | 1 read per pair | 72.787 | 0 | 5,840 |
| MongoDB | None | 32.991 | 0 | 32 |
| MongoDB | 1 read per pair | 54.291 | 0 | 32 |

Each condition sums two blocks, each lasting 286–288 ms. MySQL wrote
5,624 KiB in block 2 and 216 KiB in block 3, alongside 208 and 220 KiB
in the controls. Both paired blocks created eight internal temporary tables
and zero on disk. Database background work and Docker health checks share
these cgroups. The source of the extra block-2 writes is unresolved.
PostgreSQL's asynchronous temp counters stayed flat at the sample boundaries.
Its plans showed two 25 kB in-memory sorts and a one-batch hash aggregate.

### Migrations and maintenance

| Engine | Migration without MCP traffic (ms) | Migration with one concurrent read-only MCP query (ms) | Observed lock evidence |
|---|---:|---:|---|
| PostgreSQL | 1.211 | 744.320 | The migration waited on the reader in 125 observations spanning at least 737.852 ms. |
| MySQL | 5.324 | 753.326 | The migration's pending exclusive lock matched the reader's granted read lock in 116 observations spanning at least 741.903 ms. |
| MongoDB | 0.604 | 0.407 | The client intervals overlapped. Collection counters added zero waits and zero waiting microseconds. |

The SQL probe timed two one-row application writes on the same connection.
The first ran beside a 750 ms MCP read. The second started after two
observations of the migration waiting on that reader. Each readback began
after its update committed and returned the next counter value (21, then 22).
The experiment did not time a separate application SELECT submitted while
the migration was waiting.

| Engine | Application write beside reader (ms) | Application write after migration queued (ms) | Readback after queued write (ms) | Native evidence during the queued write |
|---|---:|---:|---:|---|
| PostgreSQL | 0.609 | 738.238 | 0.283 | In 123 samples, the application named the migration as its blocker and the migration named the reader. |
| MySQL | 0.593 | 748.254 | 0.581 | In 114 samples on the same table, the reader held `SHARED_READ`, the migration waited for `EXCLUSIVE` and the application waited for `SHARED_WRITE`. |

The cohort's application lock probe also detected both controlled waits.
PostgreSQL held locks on the partitioned parent and the low partition.
Vacuum estimated 0 dead rows on that partition before the reader, 1 during
it and 0 after release and another vacuum. This is the maintenance evidence.
MySQL's global InnoDB history list read 83, 84 and 93. Those three snapshots
establish neither retention attributable to this read nor when purge caught up.

Size a migration's session-level lock timeout to the application's budget,
or coordinate it with long reads. PostgreSQL exposes `lock_timeout` and
MySQL exposes `lock_wait_timeout` for metadata locks. The MCP's 15 s query
deadline and per-process admission control apply to its own work. We timed
one deliberately held read and one queued update per SQL engine. The full
duration of a migration or application wait needs its own bound.
[PostgreSQL lock timeout](https://www.postgresql.org/docs/19/runtime-config-client.html#GUC-LOCK-TIMEOUT)
· [MySQL metadata lock timeout](https://dev.mysql.com/doc/refman/26.10/en/server-system-variables.html#sysvar_lock_wait_timeout)

### Query plans and resource limits

- PostgreSQL pruned the point lookup to a sequential scan of 32 rows in
  the low partition. The ordered range used the high partition's primary
  key in an index-only scan. The nullable sort used a 25 kB top-N heapsort.
  The grouped query used a hash aggregate over both partitions. The fractional
  comparison cast `watts` to numeric and scanned both. The fixture partitions
  on `id` and has no index on `watts`.
- MySQL resolved the point lookup before execution. The nullable ordering
  sorted the null test, group key and ID over a 64-row scan. Grouping used
  a temporary table. The owner's plan for the compiled predicate type probe
  on the `ALGORITHM=TEMPTABLE` view reported `Zero rows (Zero limit)`.
  The data query returned the expected ID. The fixture has no index
  on `bucket`. Testing index use for this NULL test or PostgreSQL's numeric
  cast required separate indexed probes, reported below.
- MongoDB's point lookup on the view examined one index key and one document.
  Sort, group and distinct each examined 64 documents and zero index keys.
  Under the fixture's original 100 MiB settings they returned the expected
  values with disk use disabled. In the separate 64-byte probe each hit
  native error 292. Each MCP call returned the sanitized `unavailable`
  response with no partial rows. The test verified restoration of all three
  server parameters and successful ordinary sort, group and distinct calls.
  Keep the current no-spill behavior for the local scope.

All 147 replies matched individual audit receipts (47 each for PostgreSQL
and MySQL, and 53 for MongoDB). The race-enabled impact suite and the full
demo passed separately. After the demo, each engine had the 64 original
rows and zero impact objects or grants. Teardown removed the project's
containers, network, volumes and six generated login files. The commands
below produced these checks.
[AWS deployment qualification](https://github.com/lilabrooks/my-local-platform/issues/196)

### Indexed controls and disposition

Two follow-up probes used native connections and separate 100,000-row
synthetic tables on the same engine versions. The 64-row workload and
its timings above retain their original inputs.

**PostgreSQL.** The table held `watts bigint` equal to ten times `id`,
with an index on `watts`. After `ANALYZE`, both the MCP's bound
fractional cutoff and the same native fractional literal produced a scan
with a filter. A bigint control produced an index condition.

```sql
PREPARE fractional(text) AS SELECT count(*) FROM t WHERE watts > $1::text::numeric;
PREPARE integral(bigint) AS SELECT count(*) FROM t WHERE watts > $1::bigint;
EXPLAIN (COSTS OFF) EXECUTE fractional('999990.5');
EXPLAIN (COSTS OFF) SELECT count(*) FROM t WHERE watts > 999990.5;
EXPLAIN (COSTS OFF) EXECUTE integral(999990);
```

Retain PostgreSQL's native fractional comparison semantics. A team that
depends on an indexed fractional predicate should check the actual column
type, bind and plan on its own schema before setting a latency budget.

**MySQL.** With a covering `KEY b_id(bucket,id)` and every eighth bucket
NULL, both statements returned IDs 8 and 16. The first plan read all
100,000 index entries and sorted. The second read two entries in index order.

```sql
EXPLAIN ANALYZE FORMAT=TREE SELECT id FROM t
  ORDER BY (bucket IS NULL) DESC, bucket, id LIMIT 2;
EXPLAIN ANALYZE FORMAT=TREE SELECT id FROM t
  ORDER BY bucket, id LIMIT 2;
```

There is also a correctness consequence when a projected alias shadows a
nullable source column. In a bounded stdio query with `id AS reading`,
`reading AS orig` and `ORDER BY reading ASC NULLS LAST LIMIT 10`,
the old discriminator could use the source column and skip ID 8. The MCP
maintainer owns the compiler correction and its row-order and plan regressions.
[MySQL ordering follow-up][mysql-ordering]

The [larger warm comparison](https://github.com/lilabrooks/my-local-platform/pull/219)
times a different interval, from scheduled application arrival through readback.
Use each workload's own application-only blocks as its controls.

[mysql-ordering]: https://github.com/lilabrooks/my-local-platform/pull/223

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
stdio MCP read. Join it before the next round and check its answer. A
long round can delay later arrivals. Record how many are already due when
the previous round ends, maximum start lag and overlap between client
call intervals. Native overlap needs separate lock evidence. Pool the two
blocks per condition for 40 read and 40 write samples and calculate
nearest-rank p50 and p95 from the raw microseconds.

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
  and migration lock relationship. Time and verify one application update
  beside the reader and a second after the migration queues. Probe the
  three sessions and use the cohort's lock query as a positive control.
  Observe PostgreSQL vacuum or MySQL purge history. On MongoDB, run the same
  collection metadata operation alone and alongside a grouped read and
  record the native lock-counter deltas.
- Check MongoDB sort, group and distinct with disk use disabled. Only this
  separate probe lowers three memory settings to 64 bytes on the disposable
  server. Compare native and public outcomes, restore and read back the
  original settings, and repeat the ordinary reads.

Each application block has a five-second deadline. The SQL maintenance
and migration sequence has ten seconds. Stop on a deadline, wrong readback,
missing SQL lock chain, unexpected tool result, unmatched audit receipt or
failed restoration.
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
go -C services/db-mcp test -race -tags=integration -count=1 -timeout=120s \
  -run '^TestDemoApplicationImpact$' ./internal/dbmcp
make db-mcp-demo
```

The first test prints one JSON object per `IMPACT` line. The demo repeats
the behavior checks with cgroup sampling off. Before teardown, use the
fixture owners to count the original rows, remaining impact objects and
remaining impact grants. All three checks returned `64, 0, 0`.

```bash
sql="SELECT (SELECT count(*) FROM meter_events),
 (SELECT count(*) FROM information_schema.tables WHERE table_schema IN ('public','meter_demo') AND left(table_name,7)='impact_'),
 (SELECT count(*) FROM information_schema.table_privileges WHERE table_schema IN ('public','meter_demo') AND left(table_name,7)='impact_')"
docker exec "$project-postgres-1" psql -XAtq -U postgres -d meter_demo -c "$sql"
docker exec "$project-mysql-1" sh -c 'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql -NBr -u root meter_demo -e "$1"' sh "$sql"
docker exec "$project-mongo-1" mongosh --quiet meter_demo --eval '
 db.getSiblingDB("admin").auth(process.env.MONGO_INITDB_ROOT_USERNAME, process.env.MONGO_INITDB_ROOT_PASSWORD);
 const role = db.getRole("read_meter_view", {showPrivileges: true});
 print([db.meter_events.countDocuments({}), db.getCollectionInfos({name: /^impact_/}).length,
        role.privileges.filter(p => /^impact_/.test(p.resource.collection)).length].join("|"));'
```

`make db-mcp-down` removes the checkout's fixtures. After a process is
killed, run it before restarting to discard partial DDL and runtime-only
MongoDB settings. The three inventory commands printed no IDs and all six
file checks passed after this run.

```bash
make db-mcp-down
filter="label=com.docker.compose.project=$project"
docker container ls -aq --filter "$filter"
docker network ls -q --filter "$filter"
docker volume ls -q --filter "$filter"
for login in pg-owner pg-reader my-owner my-reader mg-owner mg-reader; do
  test ! -e "local/tmp/db-mcp/$login" || exit 1
done
```
