# Pooling and MySQL cancellation, November 28, 2026

The local three-engine comparison passed its declared workload, quota and
recovery checks. Both binaries returned 32 on every successful count. Under
the eight-call single-process burst, the pooled server admitted four and
returned `busy` to four on each engine. A separate quiet client succeeded
on each burst. In the 13-call shared workload, all calls succeeded on both
revisions. [Workload and thresholds](../../README.md#workload-and-thresholds)

```sh
bash services/db-mcp/baseline/compare.sh \
  686ac65964f599bcdcaa240f3abad927e1fc941b \
  bf13a32e02518847237182f2b68c259e3435154d /tmp/db-mcp-pooled-comparison pooled
```

The binaries came from Git archives. The clean comparison harness was
`bf13a32`. On November 28 in Toronto the samples started at 22:12:21 and
22:13:01. Both used Go 1.27.4 on Darwin/arm64, four warmed processes per
engine, the same 64-row seed, regular-file audit sinks and the same fixture
images at two CPUs and 1 GiB each. A separate PostgreSQL reader with the
same view grant kept the quota test independent of warm connections and
the health probe. [Pinned topology, harness and quota fixture](topology.json)

## Admission and connection reuse

Each binary matched 160 client replies to audit receipts. This includes
12 warm-ups, 135 workload attempts (131 first attempts and four retries),
and 13 recovery reads. The legacy workload verified 126 successful database
reads, a lower bound on admissions. The pooled workload recorded 123 driver
admissions, comprising 114 verified reads and nine native quota refusals.
The other 12 workload attempts received `busy` before reaching a driver.
[Legacy report](baseline.json) · [Pooled report](comparison.json)

| Engine | New connections in 15 sustained attempts, legacy → pooled | New connections in 13 shared attempts, legacy → pooled | Shared counts of 32, both revisions |
|---|---:|---:|---:|
| PostgreSQL | 15 → 0 | 13 → 6 | 13 |
| MySQL | 16 → 0 | 13 → 6 | 13 |
| MongoDB | 45 → 4 | 39 → 5 | 13 |

PostgreSQL counts established database sessions, MySQL counts server-wide
connection attempts, and MongoDB counts all new sockets. The counters can
include health probes. Warm pools retain idle capacity. In the shared cohort,
MongoDB began with 3 sockets on the legacy run and 18 on the pooled run.
The separate one-slot inventory test observed one idle data session on each
SQL engine and zero open MySQL control connections after two reads. On the
standalone MongoDB member it matched the data socket by connection ID and
counted two additional monitoring sockets.

The independent PostgreSQL login confirmed native `53300`. The nine MCP
quota attempts all returned `unavailable` on the legacy binary and `busy`
on the pooled binary. Both quota cohorts began with the holder as the only
session for that role. All 18 non-quota quiet calls per revision succeeded.
The highest quiet p95 was 19.166 ms / 8.995 ms. The slowest error reply was
6.199 ms / 7.593 ms. The slowest successful recovery call was 9.840 ms /
5.144 ms. Recovery timing
starts inside the first ordinary call after the workload and quota release.

Audit growth across cohorts and recovery was 28,115 / 30,749 bytes. Per-engine
CPU and lifetime peak RSS are in the raw reports. This single fixed-order
pair on one host does not establish a general latency improvement.

## MySQL cancellation and reader isolation

The native guard first observed an executing statement, canceled it, and
polled at 100 ms. It observed MySQL finish by 15.005 s on the legacy binary
and 9 ms on the pooled binary. The PostgreSQL observer recorded 103 ms
on both revisions. The separate 5 ms stdio probe completed its ordinary MySQL
read before the timer on both revisions. For MongoDB the pooled probe recorded
`sdk_canceled` at the client and `ok` in the server audit. The client received
no request ID. These observations leave the order of completion and delivery
undetermined. [Legacy SQL guard](baseline-sql-cancellation.json)
· [Pooled SQL guard](comparison-sql-cancellation.json)

The local `make db-mcp-demo` also held the disposable MySQL base table from
an owner connection while three catalog-approved reads ran through the
compiled stdio server. Canceling two observed reads returned both SDK calls
in 41 µs. The observer found both gone by 12.693 ms after client return,
polling at 10 ms. The third read returned 32. A separate client deadline
left zero observed reads by 13.576 ms after return. With the single control
connection occupied, the canceled read retained its slot and completed on
the native fallback after 14.990 s. A subsequent ordinary count succeeded.

Two distinct MySQL request IDs used the same native session. Rotation of a
disposable reader's credential retired it, failed closed on an invalid
replacement, and returned 32 with the new credential. Native MySQL limits
`1040` and `1226` produced audited `busy` responses. On PostgreSQL, two
requests shared one backend PID with distinct transaction-local request IDs,
read-only mode and the 15-second statement timeout.

`make db-mcp-test` passed with the race detector. `make db-mcp-pilot-test`
rehearsed the signed client locally over verified MySQL TLS. The reader
counted 32 and the observer was denied. The demo and comparison removed
their containers, volumes, networks and generated reader credentials.
Managed AWS databases, proxies, failover and shared-service capacity have
separate deployment gates. [AWS qualification #196](https://github.com/lilabrooks/my-local-platform/issues/196)
· [Shared capacity #198](https://github.com/lilabrooks/my-local-platform/issues/198)
