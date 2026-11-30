# Signed reads on larger local database fixtures

On November 29, 2026, a native reader and the compiled signed MCP client
returned the same five counts on MySQL, PostgreSQL and standalone MongoDB.
The fixture owner appended 131,072 synthetic records only after the signed
client verified the original 64-record fixture. Each engine used a fresh
Linux amd64 image on Docker Engine 29.9.3 on macOS arm64 with Go 1.27.4.
The three commands ran in sequence from 20:24:01 to 20:25:32 UTC.
[Tested source](https://github.com/lilabrooks/my-local-platform/commit/dae5ed3e791141394979b57cdf165e727ebb793f)

| Database and signed MCP tool | Canonical ready / total | Larger total | Ready | Added cohort | Station `scale-07` | Sequence 81 |
|---|---:|---:|---:|---:|---:|---:|
| MySQL 26.10.0 · `run_sql` | 32 / 64 | 131,136 | 32 | 131,072 | 8,192 | 1 |
| PostgreSQL 19.0 · `run_sql` | 32 / 64 | 131,136 | 32 | 131,072 | 8,192 | 1 |
| MongoDB 9.0.8 · `mongo_count` | 32 / 64 | 131,136 | 32 | 131,072 | 8,192 | 1 |

The canonical counts passed through the signed in-process client with the Go
race detector and through the compiled stdio client. The latter signs HTTPS
requests to a container-local test endpoint, which verifies the signature
and drives the production router and executor. After seeding, a fresh native
TLS session using the reader account counted the existing `readings` view.
The compiled client independently checked the same five answers, including
the count of rows with `state='scale'`. The private base data read and the
zero-match write both received native permission denials on all three engines.
[Owner loader and native checks](../pilot/local-scale.sh) ·
[Signed verifier](../internal/pilot/packaged_test.go)

On both populations the observer discovered no targets and its direct read
was denied before another credential lookup. The reader's cross-target
request was denied at the same boundary. The verifier also checked catalog
refusal, a native denial under a deliberately extended test catalog, failure
with an unrelated CA, and router and executor audit receipts matched by
request ID. The owner created an index on `sequence_no` in the disposable
PostgreSQL and MongoDB data. MySQL already had a primary key there.
The loader used synthetic integer keys and 16 evenly populated scale stations.

## Reproduce and verify cleanup

Run these commands from the checkout or extracted starter root.

```sh
PILOT_ENGINE=mysql PILOT_LOCAL_SCALE=1 bash services/db-mcp/pilot/rehearse.sh
PILOT_ENGINE=postgres PILOT_LOCAL_SCALE=1 bash services/db-mcp/pilot/rehearse.sh
PILOT_ENGINE=mongodb PILOT_LOCAL_SCALE=1 bash services/db-mcp/pilot/rehearse.sh
```

Each invocation packaged the canonical bootstrap, selected a random loopback
port and created temporary credentials. No extra records or loader were
included in the EC2 fixture archive. At exit the wrapper removed its imported
image tag and checked that the named container, its captured anonymous
volumes and the scratch directory were gone. Each command exited zero.
[Rehearsal and cleanup](../pilot/rehearse.sh) · [Package contents](../pilot/package.sh)

A separate `env -u PILOT_LOCAL_SCALE PILOT_ENGINE=mysql make db-mcp-pilot-test`
control stopped after the two canonical checks and verified cleanup. Both
an empty scale option and `PILOT_LOCAL_SCALE=typo` exited 2 before setup.
The module race suite and offline audit verifier passed with `make db-mcp-test`.
The two shell scripts passed ShellCheck, the workflow passed actionlint, and
the integration-tagged pilot package passed golangci-lint. The local checks
establish signed result correctness and access boundaries. Query plans, cold
reads, capacity and AWS services were outside this run.
[Independent warmed performance measurements](../scale/results/2026-11-29/README.md) ·
[Three-engine AWS pilot status](../pilot/README.md#three-engine-live-pilot)

## Rerun with TLS recovery and credential checks

From 20:58:08 to 20:59:53 UTC on November 29, the three larger rehearsals
passed again on the commit that merged the pilot credential and TLS changes.
The native reader and compiled signed client returned every count in the
table above on all three engines. The canonical 32 of 64 also passed through
the race-enabled in-process client before each owner added the extra records.
[Tested merge commit](https://github.com/lilabrooks/my-local-platform/commit/9556fedfe92b88cb2213dba06c4d10d658c48ff6)

For each engine, the verifier used an unrelated CA, restored the trusted CA,
tried an uncertified hostname on the same reachable database, and restored
the certified address. The two invalid configurations returned `unavailable`. Each
restoration returned 32. The observer was denied before credential
lookup. All expected router and executor receipts matched in both canonical
transports and in the expanded compiled-client phase. PostgreSQL restarted,
returned 32, and passed the check that both postmasters omitted the reader
password variable. Each command verified removal of its container, captured
volumes and scratch directory before the next engine started. A fourth run
with `PILOT_LOCAL_SCALE` unset completed at 21:00:19 UTC. It stopped after
the two canonical MySQL checks and verified cleanup.
[TLS checks and credential-file evidence](2026-11-29-pilot-tls-and-fixture-credentials.md)

The later expanded AWS deployments passed on all three engines at `9dafb21`.
Their signed reads followed the native 64-record check and the owner append.
The standalone canonical AWS runs were deferred. [Expanded AWS results](2026-11-29-expanded-aws-pilot.md) ·
[AWS qualification issue #196](https://github.com/lilabrooks/my-local-platform/issues/196)
