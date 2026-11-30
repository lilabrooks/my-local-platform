# Local qualification of the six database MCP pilot packages

On November 29, 2026, MySQL 26.10.0, PostgreSQL 19.0 and standalone MongoDB
9.0.8 each passed on two independently built packages. On the canonical
fixture the native and signed readers counted **64 total and 32 ready**.
On the expanded fixture both counted **131,136 total, 32 ready, 131,072
added, 8,192 at `scale-07`, and one at sequence 81**. Each test used a
fresh local Linux amd64 database under Docker Engine 29.9.3 on macOS arm64.
The three expanded profiles subsequently passed on private EC2 at `9dafb21`.
The standalone canonical AWS deployments were deferred. [Expanded AWS results](2026-11-29-expanded-aws-pilot.md)

## Artifacts, grants and recovery

The six packages were built at [`5162427`](https://github.com/lilabrooks/my-local-platform/commit/5162427764e1812a779d49d22b5b3d824aabdb9d).
The checker compared the engine, profile and per-file seed manifest with the
qualified sources. Each run rechecked `SHA256SUMS` and the matching profile
marker in both Lambda ZIPs and the fixture. Fresh keys change the archive
hash on repackaging. Keep live candidate files private.

| Engine | Profile | Fixture archive bytes | Fixture archive SHA-256 |
|---|---|---:|---|
| MySQL | canonical | 297,383,936 | `6d646354b430a4e31b5c8c0fa01676bca3e84266c916685ac46c2d89a3e7ad1c` |
| MySQL | expanded | 297,389,056 | `5f06e4dbb94d4c67ae8013c77a6d29f167beb47e5076212c8f968c9f8e770942` |
| PostgreSQL | canonical | 124,497,920 | `31bf0e9844dd9ea320bef9b38a0a7b412cb65e8196642e16279bb73704720081` |
| PostgreSQL | expanded | 124,503,040 | `060bf1e1aec2d150c5591fdc855307c33dc0d27ab819ef70ad6b75391476e5e2` |
| MongoDB | canonical | 397,729,280 | `81078a2da9bb6d6ec5a983dacf1f19fed7c004d7289d62209d4b79270ac62a1f` |
| MongoDB | expanded | 397,734,400 | `5ea461dd2794784aef6cb36c164c111dafceaeee80558829dcf74c6653c19770` |

The in-process race test and the compiled stdio client exercised the canonical
reader. The compiled client also exercised the expanded population. It signed
requests over loopback HTTPS to the production router and executor. Observer
and cross-target requests were denied before credential retrieval. Native
base reads and zero-match writes received permission denials. Both TLS
failures recovered with the correct CA and host. Router and executor audit
records matched by request ID.

Each expanded archive ran again in a fresh container with a fixture-owner
constraint that interrupted the actual packaged loader. MySQL rolled back its
single insert and PostgreSQL its transaction. Both retained zero added rows.
MongoDB committed its first 1,024 documents and refused a retry against that
partial population. After the fixture owner removed the test rule and partial
data, the exact loader succeeded. A duplicate invocation on each completed
population failed its native precondition. The private bootstrap publishes
the reader secret only after successful native verification. Every local run
verified removal of its container, anonymous volumes and temporary files.
[Bootstrap](../pilot/prepare-dataset.sh) · [Recovery rehearsal](../pilot/rehearse-seed-failures.sh)

## Timing and storage

These are single observations from the clean expanded runs. Native qualification
starts at the canonical native check and ends after the expanded checks and
storage observations. The cloud instance, image download and secret publication
require separate timestamps in AWS.

| Engine | Owner load (s) | Native qualification (s) | Largest sampled filesystem increase (KiB) | Engine-reported data bytes | Engine-reported index bytes |
|---|---:|---:|---:|---:|---:|
| MySQL | 0.575 | 1.894 | 32,684 | 16,384 | 0 |
| PostgreSQL | 0.379 | 1.695 | 45,484 | 10,084,352 | 2,957,312 |
| MongoDB | 2.028 | 5.419 | 80 | 4,096 | 172,032 |

The sampler read the Docker filesystem before and after the load and every
second during it. Other Docker allocations share that filesystem. MySQL
reported 16,384 data bytes and MongoDB 4,096 storage bytes immediately after
the insert. These early figures cannot establish the eventual on-disk
size. Record the actual provisioned disk and the dedicated instance's
observations before using the measurements for pricing or capacity decisions.

The query schedule used by the live verifier and the compiled local test was
checked at [`d0d29f2`](https://github.com/lilabrooks/my-local-platform/commit/d0d29f2bd1d4b0dfa045148ae88a279b3f9f8140)
on the same three expanded archives. Each first and repeat call yielded the
same count, a distinct request ID and a matching audit record. The table gives
client wall time. Native verification, the ready count and other signed counts
ran before these calls. They do not establish cold-storage latency or
concurrent-user throughput.

| Engine | First station | Repeated station | First point | Repeated point |
|---|---:|---:|---:|---:|
| MySQL | 19.6445ms | 19.702708ms | 2.508ms | 1.256125ms |
| PostgreSQL | 6.609083ms | 7.556083ms | 4.619958ms | 1.052208ms |
| MongoDB | 24.389083ms | 23.271167ms | 2.32425ms | 1.144ms |

## Saved plans and reproducible checks

Terraform 1.17.2 and AWS provider 6.74.0 produced saved binary root plans
for the qualified PostgreSQL expanded archive. The test used a local backend,
synthetic previously staged bucket, object version and caller roles, and
loopback provider endpoints. In identity staging the new router's environment
was unknown and the checker used its known Terraform inputs. The hourly plan
rendered both Lambda profiles, PostgreSQL port 5432 and the exact EC2
bootstrap. The staged object remained a no-op. Its bucket, key, version and
digest matched the bootstrap fetch, followed by native verification before
secret publication. The saved hourly plan showed the selected 35 GiB volume
and 11-minute startup timeout. These were test inputs.

| Saved plan | SHA-256 |
|---|---|
| Identity | `522c83ef1f2a06b6108068839d12f9a883f23205f78128228d682eedd887dfa4` |
| Hourly | `c6290d35ae644db528a622e4703b9953725c2f782041571b3f830635e25530a6` |

Both phases rejected mismatched profiles and seeds. The checker also rejected
the canonical archive, a certificate window extending past expiry and a
window shorter than startup. Six independent changes to the rendered plan
were rejected for the bucket, key, S3 version, fixture digest, startup timeout
and disk size. Nine checker unit tests, ten mocked Terraform plans, the Go race
suite and offline CloudWatch and deployment-profile tests passed. [Plan checker](https://github.com/lilabrooks/my-local-platform/blob/5162427764e1812a779d49d22b5b3d824aabdb9d/scripts/check-db-mcp-pilot-plan.py)

From the reviewed checkout, create a new private output directory per engine
and profile. Use the same expanded files in fresh containers for clean and
recovery runs.

```sh
export PILOT_ENGINE=postgres PILOT_DATASET=expanded
candidate_dir="$HOME/db-mcp-proof-$PILOT_ENGINE-$PILOT_DATASET"
bash services/db-mcp/pilot/package.sh hourly "$candidate_dir"
bash services/db-mcp/pilot/rehearse.sh "$candidate_dir"
PILOT_SEED_FAILURES=1 bash services/db-mcp/pilot/rehearse.sh "$candidate_dir"
```

Repeat with `mysql` and `mongodb`. For the three canonical candidates use
`PILOT_DATASET=canonical` and the ordinary rehearsal. Each new paid run
needs a qualified candidate, current budget headroom, approval and a
cleanup window. The expanded run record includes AWS startup, IAM,
CloudWatch and service-native teardown. Per-run billing remains open.
[Campaign runbook](../pilot/README.md#larger-signed-aws-run)
