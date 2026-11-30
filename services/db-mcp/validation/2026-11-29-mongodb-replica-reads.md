# MongoDB secondary reads through the database MCP

On November 29, 2026 (Toronto), the first ordinary MCP read after a
journaled write saw the unique marker on the secondary. Its reply reached
the client **1.754 ms after the writer acknowledged the insert**. When the
only secondary entered maintenance, the same MCP process returned
`unavailable`. Its first read after maintenance returned the marker, which
had been written before maintenance began.

## Topology and member attribution

The test used MongoDB 9.0.8 from the [pinned local Compose file][compose],
Go 1.27.4 on macOS arm64, and Docker Desktop engine 29.9.3. Two
authenticated members shared a network namespace so the host client and
both processes could resolve the advertised `localhost` addresses. Each
member had its own data volume. The host published both ports on loopback.

| Member | Address | Votes | Priority |
|---|---|---:|---:|
| Primary and sole voter | `localhost:59195` | 1 | 1 |
| Secondary | `localhost:59196` | 0 | 0 |

An owner created the synthetic view and its `find`-only reader, then waited
for both members to acknowledge setup. The catalog specified the primary
as its seed, `replica_set = "freshness"`, `read_preference = "secondary"`
and verified TLS with the disposable CA. A native session using the reader
login received MongoDB error 13 for both a base collection read and a
write. All four MCP probes used one compiled `mlp-db-mcp` process and
one stdio client session. [Fixture][fixture] · [Probe implementation][test]

The executable includes its request ID in the MongoDB aggregate command's
`comment`. Each member's diagnostic log selected aggregates on `readings`
from the `meter-mcp` application. Owner clients pinned to individual
members read those logs and confirmed each member's identity with
`replSetGetStatus`. The test also matched each ID to the MCP's metadata-only
audit. The timings include the filtered diagnostic logging and local
client and driver overhead. [MongoDB filter behavior][profiling]

## What the client saw

| MCP probe | Result | Call duration | Elapsed to reply | Matching aggregates, primary / secondary | MCP request ID |
|---|---|---:|---|---|---|
| Before insert | Marker absent | 29.596 ms | | 0 / 1 | `393f10187b4c83f2fb1f1697a1e407fd` |
| First after insert | Marker present | 1.753 ms | 1.754 ms from write acknowledgement | 0 / 1 | `ee9101ef1a72d5ab8380cfc66c1740e1` |
| Secondary in maintenance | `unavailable` | 5.002478 s | | 0 / 0 | `633cbe1b231c82e968be8cd38d3a91e6` |
| First after release | Marker present | 5.177 ms | 5.177 ms from maintenance-release acknowledgement | 0 / 1 | `6366b0f236ecb25c562fd8f058144414` |

The native owner inserted a fresh marker on the primary with
`{w: "majority", j: true}`. With one voting member the primary could
acknowledge the journaled write on its own. The monotonic clock started
on the client immediately after `InsertOne` returned. The test issued the
first read immediately, with a 25 ms pause scheduled only after a miss.
The first read already returned the marker. That sets an upper bound on
observed visibility for this sample. The instant the secondary applied
the write is unknown. [MongoDB write concern][wc]

The owner put the secondary into maintenance and confirmed its state was
`RECOVERING`. The primary remained `PRIMARY` with a write majority of one.
The independent native reader could still read the marker from the primary.
The MCP's strict-secondary request returned `unavailable` in 5.002478 s.
The driver has a five-second server selection timeout. Neither member
logged a matching aggregate for that request. [Maintenance behavior][maintenance]

The recovery clock started when the owner received the reply to
`replSetMaintenance: false`. The next MCP read began about 1 µs later
and succeeded on the secondary. There was no intervening readiness
poll or client restart. The owner then confirmed the member was back
in `SECONDARY`. Durations in the table are rounded to microseconds.
Nothing was written during maintenance, so this probe shows the secondary
serving reads again. It doesn't measure how fast a returning secondary
catches up on writes it missed.

## Reproduce and clean up

From the project root, with Docker Compose, Go, Bash and OpenSSL on the
host and loopback ports 59195 and 59196 free, run the following at
[tested revision `fdca321`][rev].

```sh
bash services/db-mcp/replica/run.sh
```

The script builds the executable, creates a private CA and random password
files, provisions two MongoDB members in a uniquely named Compose project
and runs `TestMongoReplicaFreshness`. On exit it removes the project and
scratch directory and checks Docker's container, network and volume
inventories by project label. The run passed with **four matched MCP audit
records and zero fixture containers, networks or volumes remaining**.

This result covers one local strict-secondary topology and a secondary
maintenance interval. SQL replicas, MongoDB elections, network partitions,
catch-up after missed writes and AWS-hosted targets need their own
measurements before a team promises
read freshness or recovery time. [AWS qualification (#196)][hosting]

[compose]: ../../../local/docker-compose.db-mcp.yml
[fixture]: ../replica/run.sh
[hosting]: https://github.com/lilabrooks/my-local-platform/issues/196
[maintenance]: https://www.mongodb.com/docs/manual/reference/command/replSetMaintenance/
[profiling]: https://www.mongodb.com/docs/manual/reference/configuration-options/#mongodb-setting-operationProfiling.filter
[rev]: https://github.com/lilabrooks/my-local-platform/commit/fdca3218a4c0a8ad9bdef00d261d6c93be39ae59
[test]: ../internal/dbmcp/replica_test.go
[wc]: https://www.mongodb.com/docs/manual/core/replica-set-write-concern/
