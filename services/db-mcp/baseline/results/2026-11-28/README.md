# Three-engine baseline, November 28, 2026

Both revisions returned 32 on every successful read. Each matched 160 tool
replies to the local OS caller's audit records. That includes 12 warm-ups,
126 successful workload reads, nine PostgreSQL quota errors and 13 successful
recovery reads. The quota occupied the only slot for the reader. All nine
attempts returned `unavailable`, including four retries and one quiet client.

On November 28 in Toronto, the baseline started at 20:33:02 and the comparison
at 20:33:42. The JSON timestamps use UTC on November 29. Both binaries ran
on Darwin/arm64 with Go 1.27.4 against the same running Docker fixtures. Each
engine had two CPUs, 1 GiB and the same 64-row seed. The observer and the four
warmed stdio processes used identical schedules on the two revisions.
[Workload and thresholds](../../README.md) · [Pinned images and seed](topology.json)

```sh
bash services/db-mcp/baseline/compare.sh \
  686ac65964f599bcdcaa240f3abad927e1fc941b \
  13b39b86eba3bcdf3e8aebcd52bcfc366e9c9338 /tmp/db-mcp-nov28-comparison
```

## What the quiet client experienced

Numbers in each cell show `686ac65` / `13b39b8`, in milliseconds.
The shared workload offered 12 reads across three MCP processes while a
fourth process made an ordinary read. Each quiet call overlapped at least one
other client attempt. All 18 quiet reads outside the quota succeeded on each
revision. The longest recovery took 9.6 ms / 8.6 ms, within the one-second
target on both.

| Engine | Burst p95 | Sustained p95 | Shared p95 | Quiet read during shared workload |
|---|---:|---:|---:|---:|
| PostgreSQL | 11.9 / 98.1 | 14.8 / 169.5 | 15.1 / 21.1 | 13.4 / 16.0 |
| MySQL | 6.8 / 9.0 | 8.1 / 8.4 | 34.0 / 9.1 | 10.1 / 7.4 |
| MongoDB | 11.6 / 14.7 | 14.9 / 8.8 | 18.5 / 24.1 | 16.6 / 18.9 |

PostgreSQL's 169.5 ms sustained p95 on the comparison revision is the largest
observed tail. With 15 attempts the nearest-rank p95 is the slowest one.
One fixed-order pair on a shared host leaves the cause unresolved. During
the quota, all errors arrived within 8.4 ms / 5.4 ms. After release, the
quiet read returned 32 in 5.5 ms / 6.2 ms. The independent database login
received PostgreSQL code `53300`. The three ordinary retry cohorts on each
revision succeeded on the first attempt.

## What the databases and audit observed

| Engine | Sampled peak connections during shared workload, baseline / main | Native connection counter increase, baseline / main |
|---|---:|---:|
| PostgreSQL | 13 / 6 | 13 / 13 |
| MySQL | 12 / 6 | 13 / 13 |
| MongoDB | 42 / 42, starting at 3 | 39 / 39 |

The SQL peaks count reader sessions. MongoDB counts all sockets, including
driver monitoring connections. Even with in-workload samples, very short
sessions can escape observation. For example, the comparison MySQL burst
returned nine counts, with a sampled peak of zero and nine native connection
attempts. The initial harness rehearsal sampled only every 20 ms and several
bursts ended before its first tick. The published pair used earlier samples
and native counters with the same workload, bounds and fixed sample size.

The separate SQL guard confirmed an active statement before issuing
cancellation. The PostgreSQL observer saw it disappear after 103 ms / 102 ms.
MySQL took 14.904 s / 14.905 s against its 15-second database timer.
These intervals start at the cancel signal and include 100 ms polling.
[Historical SQL guard](baseline-sql-cancellation.json) · [Main SQL guard](comparison-sql-cancellation.json)

The separate ordinary MySQL count finished before its 5 ms cancel timer in
both runs. On PostgreSQL and MongoDB the SDK returned a local cancellation
in both runs, and the observer counted zero active reads at all three
post-return samples. The server recorded `canceled` / `ok` on PostgreSQL and
`ok` / `canceled` on MongoDB. A locally canceled SDK call yielded no response
ID. The dedicated process made exactly one call, which let the harness
associate the audit outcome with that probe. These short reads give no
bound for canceling an already executing MongoDB aggregation.

The audit files grew by 28,075 / 28,086 bytes across cohorts and recovery.
The per-engine reports include successful p50 and p95, native counts, child
CPU time and peak RSS. Both revisions drained stderr to regular files. The
run verified container, volume, network and generated credential cleanup for
its private Compose project. [Baseline report](baseline.json) · [Main report](comparison.json)

Issue #192 remains open for the comparison after connection reuse and
server-side MySQL cancellation land. Shared-service capacity and impact on a
separate application need their own measurements.
[Load baseline #192](https://github.com/lilabrooks/my-local-platform/issues/192) · [Connection reuse #189](https://github.com/lilabrooks/my-local-platform/issues/189) · [MySQL cancellation #190](https://github.com/lilabrooks/my-local-platform/issues/190)
