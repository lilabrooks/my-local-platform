# Application latency alongside local database MCP reads

## Workload and stop conditions

Use the checkout's disposable PostgreSQL, MySQL and standalone MongoDB
fixtures. Each database gets 64 synthetic rows with an indexed integer key,
a numeric reading, a nullable group key and a private application counter.
PostgreSQL splits the keys evenly across two range partitions. MySQL also
exposes a fixture view with `ALGORITHM=TEMPTABLE`. The MCP reader gets its
ordinary view grant. A separate native connection uses the fixture owner
login for one application operation: increment the private counter on key
17 in autocommit, then read it back. The test verifies every committed value.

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

Run the following checks after the timed workload:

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
