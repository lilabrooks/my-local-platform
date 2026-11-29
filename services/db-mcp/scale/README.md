# Local scale comparison

This opt-in run asks how an indexed lookup and a broad count affect a native
application sharing the database. Both MCP calls return a single integer.
[November 29 local results](results/2026-11-29/README.md)

## Reproduce

Use a clean Git checkout, Go, Bash, jq, OpenSSL and a local Docker Compose
installation with cgroup v2, support for the Compose `!override` tag, the
repository's pinned images and at least 2 GiB free on the database volume's
backing filesystem inside Docker. From the repository root, supply an
unused directory name under an existing writable parent outside the checkout.

```bash
bash services/db-mcp/scale/run.sh /tmp/db-mcp-scale-sample
```

The wrapper reserves that name before starting Docker. A complete result
has both `observations.jsonl` and `topology.json`. The wrapper publishes the
final topology only after the workload, cleanup and observation export
succeed. On failure, any captured observations stay in that directory for
diagnosis. Use a fresh destination for a retry. Generated logins live in
private scratch space.

The script creates a fresh Compose project, assigns random loopback ports,
generates temporary logins and limits each database to two CPUs and 1 GiB.
It runs the engines sequentially on ordinary Docker volumes. Each engine
receives 131,072 rows or documents, one sixteenth in each of 16 buckets,
with a 192-byte payload made of three copies of the hexadecimal SHA-256 of
the decimal ID. That is 24 MiB of uncompressed payload per engine. The
fixture owner seeds a primary or unique integer identity, a MongoDB index
on the public ID, and an ordinary reader view exposing only ID and bucket.
The owner verifies the row count, records native data/index storage and
configured cache, and stops if the relation exceeds 128 MiB or free space
falls below 2 GiB at the seed checks. MySQL includes its clustered primary
key in table data. MongoDB reports collection and index storage after a
checkpoint. PostgreSQL reports table and index allocation. These accounting
methods differ.

## Workload and stopping conditions

The native application uses a single owner connection to update a private
counter in autocommit and read its expected value back from each of 72
deterministic keys in 16 clusters. One serial application worker receives an
arrival every 15 ms. Independently, one real stdio MCP reader receives 12
arrivals 90 ms apart per paired block. A slot expires at its next arrival
and counts as missed. A slow database operation cannot postpone the other
client's schedule. The post-block check uses a fresh application write/readback and an
indexed MCP count on the existing clients.

Each engine runs application only, indexed and broad, then repeats the
three blocks in reverse. The indexed count targets ID 17
and must return 1. The broad count targets unindexed bucket 7 and must
return 8,192. The native app reads all 72 keys and the MCP runs both shapes
before timing starts. Reversing the order balances a simple linear drift.
Cache and background work can still carry over between these warm blocks.
The fixed schedule ends after the sixth block even if the counters stay
quiet.

Each block lasts at least 1.08 s and has a six-second deadline. The full
Go test has three minutes. A bad readback, unexpected MCP response, audit
mismatch, failed recovery or missed resource bound stops the comparison.
After the final application-only block, the observer checks for active
benchmark reads with a three-second deadline and times a fresh readback
and indexed MCP count. Owner-side execution plans follow that check.
The wrapper verifies removal of every container, volume
and network bearing its Compose project label and deletes the temporary
passwords. A failed run returns a nonzero exit.

The JSONL records include each completed slot, its start time from the
block epoch in microseconds, and its operation durations. Subtract the
nominal arrival from the start to obtain scheduling delay. Add elapsed
service time to obtain latency from the offered arrival. Expired slots were
never issued and have no observed completion latency. For paired blocks,
overlap can be recomputed from the two sets of client intervals. Database
execution overlap is unmeasured. PostgreSQL checks the specific app
backend's lock wait every 25 ms. MySQL reports global InnoDB row waits.
MongoDB reports server-wide collection waits. Native units and scopes
differ. Per-container cgroup CPU and block I/O include background work,
health checks and observation. Engine cache reads can hit the OS cache.

The measured size is a single local working set. It qualifies neither
disk-bound workloads nor multi-client, replica or managed AWS capacity.
