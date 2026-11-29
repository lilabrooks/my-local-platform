# Application latency during larger local MCP counts

On November 29, 2026, between 15:31:55 and 15:32:20 UTC, one run on macOS
arm64 compared application work under three conditions on each local
engine. Every timed broad count returned 8,192 and every timed indexed
count returned 1. After recovery, the fixture owner collected one execution
plan per query shape on each engine. Each broad plan showed a scan of all
131,072 records. Broad-count p95 was higher on all three engines, and each
database container used more CPU across the broad blocks than across the
indexed blocks. Only MySQL showed
successively higher application pair p95 in the
application-only, indexed and broad conditions.

[Measured source](https://github.com/lilabrooks/my-local-platform/commit/b61b290eeeb1530423dcee0c9940c21bdebb73a7)
· [Workload and bounds](../../README.md)
· [Raw observations](observations.jsonl)
· [Image digests, resource limits and cleanup](topology.json)

The wrapper at the measured revision exported the temporary Compose
credentials. The published wrapper places them in a private Compose
environment file. Both versions configure the compiled MCP with the same
view-only reader. The workload, seed and Go test sources match the
measured revision.

## Application and MCP measurements

Each row combines two 1.08-second blocks. The application offered 144
writes across 72 spread keys per condition, each followed by a verified
native readback. In the paired blocks the independent MCP client offered
24 counts per condition and completed every call. Read and write timings
start at the driver call. Pair latency starts at the nominal application
arrival and ends at the verified readback. Missed slots count separately.
All percentiles use the nearest rank among completed operations.

| Engine | Concurrent read-only MCP traffic | Application completed / offered | Application read p95 (ms) | Application write p95 (ms) | Application pair p95 from arrival (ms) | MCP count p95 (ms) | Database container CPU (ms) |
|---|---|---:|---:|---:|---:|---:|---:|
| PostgreSQL | None | 144 / 144 | 0.515 | 1.144 | 2.491 | — | 59.892 |
| PostgreSQL | Indexed count | 143 / 144 | 1.171 | 1.871 | 4.834 | 6.075 | 101.336 |
| PostgreSQL | Broad count | 144 / 144 | 0.479 | 1.238 | 2.652 | 20.548 | 338.171 |
| MySQL | None | 144 / 144 | 0.744 | 2.053 | 3.800 | — | 127.721 |
| MySQL | Indexed count | 144 / 144 | 0.920 | 2.792 | 4.499 | 4.510 | 91.082 |
| MySQL | Broad count | 144 / 144 | 1.181 | 3.200 | 5.050 | 13.784 | 326.668 |
| MongoDB | None | 140 / 144 | 1.535 | 2.152 | 8.143 | — | 116.340 |
| MongoDB | Indexed count | 144 / 144 | 0.477 | 0.948 | 2.397 | 3.138 | 78.177 |
| MongoDB | Broad count | 144 / 144 | 0.511 | 1.005 | 2.360 | 22.208 | 765.337 |

PostgreSQL missed one slot in its second indexed block. MongoDB missed
four in its final application-only block. The blocks share caches and run
in a fixed order. Their tails do not establish that indexed reads impaired
PostgreSQL more than broad reads, or that broad reads improved MongoDB.
The MySQL comparison warrants checking an adopting application's actual
latency budget and access patterns before changing its index or reader
limit.

To reproduce the figures from the raw slot timestamps and counters, run
this command from the repository root.

```bash
jq -s -f services/db-mcp/scale/summary.jq \
  services/db-mcp/scale/results/2026-11-29/observations.jsonl
```

## Scan work, cache and recovery

Each image had two CPUs and 1 GiB of memory. The following sizes use
engine-reported allocation. PostgreSQL and MySQL had 128 MiB database
caches, and MongoDB had a 256 MiB WiredTiger cache. A container block read
measures I/O inside the Docker VM, whose backing storage and host caches
can affect delivery.

| Engine | Table or collection / separate indexes (MiB) | Indexed and broad execution plans | App and reader recovery (ms) |
|---|---:|---|---:|
| PostgreSQL 19.0 | 30.16 / 2.82 | Index-only lookup, 0 heap fetches. Sequential scan matched 8,192 and discarded 122,880 with 3,857 shared-buffer hits. | 3.849 |
| MySQL 26.10.0 | 41.55 / 0 | Primary-key lookup resolved before execution. Table scan visited 131,072 and matched 8,192. The table figure includes its clustered primary key. | 7.498 |
| MongoDB 9.0.8 | 12.25 / 2.61 | Point lookup examined 1 key and 1 document. Broad count examined 0 keys and 131,072 documents. | 2.596 |

The broad blocks recorded zero container block reads on all engines.
MySQL's first indexed block recorded four InnoDB buffer-pool reads and
64 KiB of container block reads. Its first application-only block recorded
about 79.5 MiB of container writes. PostgreSQL's first application-only
block recorded 1.75 MiB of database temporary bytes. The short windows
include setup-related or background work and PostgreSQL statistics can
arrive late. These totals cannot identify the responsible statement.

PostgreSQL observed zero application lock waits in 258 samples. MySQL's
global InnoDB row-lock waits and MongoDB's collection wait counters
stayed flat. The recovery column measures elapsed time from the first
post-block active-read check until an owner write/readback and an indexed
MCP count both succeeded. Each engine showed zero active benchmark reads
at that check and matched all 51 MCP replies to individual audit receipts.
Cleanup found zero project containers, volumes and networks.

This single warmed, low-concurrency study establishes the extra scan work
for this predicate. The measured evidence supports checking access paths on
frequently queried views. It supplies no universal index, storage tier or
concurrency limit. A disk-bound or AWS result would require a separately
selected working set and topology with an application owner's workload
and latency budget.
