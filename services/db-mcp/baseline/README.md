# Local database MCP load baseline

This comparison drives two compiled stdio servers against the same disposable
PostgreSQL, MySQL and MongoDB fixtures. Each ordinary read counts the 32
ready readings. It exercises the local OS account and shared database reader.

From the repository root, pass two Git revisions and a new output directory.
The script needs Go, Docker Compose, jq and shasum. The loopback fixture ports
58432, 58306 and 58017 must be free.

```sh
bash services/db-mcp/baseline/compare.sh 686ac65 13b39b8 /tmp/db-mcp-first-comparison
```

For the post-fix comparison pass `pooled` as the fourth argument. The
historical binary uses the legacy quota outcome. The script checks for clean
service and harness sources and records the exact harness commit before the
run. The second revision supplies the Compose file, seed, catalog and reader
credentials for both binaries. A dedicated PostgreSQL quota login has the
same view grant and a separate target in each client catalog. The health
probe and warmed data pools keep their ordinary login throughout.
The script records the pinned image digests and seed tree, sets each fixture to two
CPUs and 1 GiB and runs the historical binary first. Each revision uses four
fresh stdio processes per engine, warmed with one successful count each.
Stderr goes directly to regular files throughout both runs. The script
removes its own containers, volumes, network and generated credentials before
publishing either result. It leaves other Compose projects alone.

## Workload and thresholds

Choose the limits before looking at the timings. For this fixture, an ordinary
read should return 32, a caller should receive an overload or quota response
within one second, and the first quiet read after pressure ends should
succeed within one second. The quiet client's successful p95 target is one
second under the normal workload. The pooled comparison uses eight process slots and four per target.
Both binaries receive the same schedule and audit sink.

| Cohort | Offered work per engine and revision |
|---|---|
| Burst | Eight simultaneous counts from one stdio process. |
| Sustained | Twelve counts from one process, one every 100 ms. |
| Shared | Twelve simultaneous counts split evenly across three processes using the same reader. |
| Retry | Four counts. Each can retry once after 100 ms on `busy`, `timeout` or `unavailable`. |
| Native quota | PostgreSQL only. One idle fixture login occupies the quota role's sole slot. Four counts use the same retry policy. An independent login checks native SQLSTATE `53300`. |

A fourth, quiet process submits a count at the start of each cohort and two
more during the sustained cohort. Once the work finishes and any quota has
been restored, it submits a separate recovery count. The largest burst offers
13 simultaneous counts including the quiet client. Each attempt has a
five-second deadline. The entire stdio measurement has a three-minute
deadline per revision. A quiet run and a retry cohort with no retries are valid
observations.

One additional stdio process per engine cancels a single ordinary count after
5 ms unless the reply arrives first. The observer samples active fixture reads
after the client returns, at nominal offsets of 0, 100 and 1,000 ms. A count
can finish between samples or before cancellation. The existing native SQL
transaction-guard test on each revision independently observes an active
statement before canceling it and times its disappearance. It runs outside the
stdio cohorts. Its observer polls at 100 ms and its database timer is 15 s.

## Reading the evidence

- `logical` includes the quiet client. `offered` counts attempts including
  retries. `first_attempts` and `retries` split these counts.
  `completed_replies` includes errors. `confirmed_db_reads` counts verified
  results and gives a lower bound on legacy admissions. The pooled executor
  records whether each call acquired a driver slot. `admitted_to_driver`
  counts these receipts, including attempts refused later by a native quota.
  `public_refused_or_busy` counts those two specific codes. A native quota
  rejection can surface under another code. The recovery call is reported
  separately. Latency percentiles use nearest rank among successful attempts.
- The harness also checks how many quiet calls overlapped another foreground
  attempt on the client clock. A persistent observer counts connections
  before release, starts its first in-workload sample after 2 ms, waits 5 ms
  after that sample and 20 ms between later samples. The peak includes only
  observations completed inside the workload window. A null peak means no
  sample completed in that window. Every peak is a lower bound. PostgreSQL and
  MySQL count sessions for the reader, including applicable fixture health probes.
  The PostgreSQL quota cohort samples only its dedicated role.
  MongoDB reports all connections, including driver monitoring sockets and
  the observer. Compare MongoDB's peak with its own starting count.
- Before and after each cohort the observer also reads PostgreSQL's database
  session counter, MySQL's global connection attempts or MongoDB's total
  connections created. Deltas include health probes and monitoring sockets
  where applicable. Database statistics may be published after a short cohort.
- All warm-up, cohort and recovery replies must match the request ID, target,
  operation, response bytes, outcome and OS caller in the corresponding
  process's audit. Client-supplied MCP implementation names are not trusted
  identities. The canceled call has its own audit file. If the SDK ends the
  call locally, it can have no returned ID to match. Reports contain aggregate
  counts and timings only.
- CPU time sums the four measured child processes. Peak RSS is the largest
  lifetime high-water mark among them. These figures exclude the client,
  fixture databases and separate cancellation process. Open descriptors were
  not sampled. Per-cohort audit bytes include the recovery call.
- The comparison fails on a wrong count, missing receipt, unexpected
  quota classification or retry count, or a missed one-second error,
  quiet-success p95 or recovery target. Ordinary quiet calls must succeed.
  Recovery measures the duration of the subsequent successful call after
  pressure and the quota are released.
- One ordered sample on a shared machine measures this topology. Shared-service capacity,
  attribution across environments and effects on a separate application
  require their own evidence.
