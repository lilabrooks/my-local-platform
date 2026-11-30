# Three-engine expanded AWS pilot

On November 29, 2026 (Toronto), the signed MCP reader counted **131,136 records**
on MySQL, PostgreSQL and self-hosted MongoDB in the personal AWS account.
Each engine ran alone on a private `t3.small` in `us-east-1` with an encrypted
35 GiB gp3 volume and standard CPU credits. The packager, stdio client and
verifier came from the same clean tree. [Tested revision `9dafb21`](https://github.com/lilabrooks/my-local-platform/commit/9dafb21ef837d56be5c87a9de501471beed4ce13)

## What the readers counted

| Check, on each engine | Reader and timing | Result |
|---|---|---:|
| Starting fixture | Native database reader before the owner append | 64 total, 32 ready |
| Expanded fixture | Native reader, then signed MCP reader | 131,136 total, 32 ready |
| Appended records | Both readers after the owner added the cohort | 131,072 |
| Station `scale-07` | Both readers, then one signed repeat | 8,192 |
| Sequence 81 | Both readers, then one signed repeat | 1 |

The original 64 were included in the signed total. The local rehearsal also
ran a signed count before the append. In AWS the fixture published the reader
credential only after the native expanded counts and grant checks passed.
A separate **signed 64-only AWS deployment** was deferred on each engine.
Revisit it when a team selects that package for AWS or needs a controlled
comparison at different dataset sizes. [Six local package results](2026-11-29-pilot-dataset-profiles.md) ·
[Remaining AWS work (#196)](https://github.com/lilabrooks/my-local-platform/issues/196)

## Identity, access and audit

Each freshly packaged archive passed the clean and interrupted-load local
rehearsals. Before applying each stage, the operator checked the saved plan
against the engine, dataset, seed and files. The exact object version read
back from private S3 matched the local fixture digest. The hourly verifier
also checked the deployed Lambda ZIP hashes and profiles. [Pilot runbook](../pilot/README.md#check-the-saved-plan-for-the-approved-engine) ·
[Signed verifier](../internal/pilot/live_test.go)

| Live verification per deployment | Observed result |
|---|---|
| Identity stage, executor absent | Both IAM identities matched. The reader discovered its target and received `unavailable` on a query. The observer discovered zero targets and received `denied`. CloudWatch matched six router request IDs. |
| Expanded database stage | The signed reader used `run_sql` on MySQL and PostgreSQL and `mongo_count` on MongoDB. CloudWatch matched 12 router request IDs and seven executor reads. The observer's known-target denial produced zero executor records through the five-second post-delivery check. |
| Direct invocation and native grants | Both caller roles received AWS access denials for a direct Lambda invocation dry run on both functions in the database stage. The native reader used verified TLS and was denied a base-data read and a write. The fixture owner performed the append. |
| Credential path | CloudTrail matched one successful fixture-role `PutSecretValue` and seven executor-role `GetSecretValue` events to the intended secret and private endpoint within each run. |

## Timings and storage

Each pair below is the first signed call and its one repeat. The client
measured the round trip. The executor logged its own elapsed milliseconds
under the same request ID. Bootstrap includes image loading, native
verification and credential publication. It starts after instance launch.

| Database | Owner load (s) | Bootstrap (s) | Station client (ms) | Station executor (ms) | Point client (ms) | Point executor (ms) |
|---|---:|---:|---|---|---|---|
| MySQL | 1.056 | 466 | 152.0 / 190.2 | 40 / 42 | 173.6 / 147.1 | 7 / 6 |
| PostgreSQL | 1.011 | 441 | 169.1 / 168.5 | 18 / 15 | 139.7 / 111.9 | 6 / 8 |
| MongoDB | 15.279 | 182 | 196.0 / 126.1 | 37 / 37 | 105.8 / 96.1 | 2 / 2 |

| Database | Early engine data / index (bytes) | Filesystem initial / sampled peak / final (KiB) | CPU-credit samples | EBS samples / read operations |
|---|---:|---|---:|---|
| MySQL | 16,384 / 0 | 4,374,624 / 4,409,324 / 4,409,324 | 1 | 9 / 22,378 |
| PostgreSQL | 10,084,352 / 2,957,312 | 3,622,428 / 3,622,428 / 3,521,560 | 2 | 8 / 14,401 |
| MongoDB | 3,125,248 / 2,510,848 | 4,930,756 / 4,939,348 / 4,939,348 | 1 | 3 / 21,995 |

Filesystem usage was sampled once per second during the owner load. Engine
allocation was read immediately afterward and can change as storage settles.
CloudWatch reported minimum CPU-credit balance over 300-second periods and
the sum of volume read operations over 60-second periods. The observation
windows included startup. Native queries had already read the dataset before
the signed timings. Cold-cache behavior, application impact and concurrent
reader capacity require their own measurements. [Team workload tests](team-adoption-testing.md#protect-the-shared-application-under-load)

## Cost and verified cleanup

Times are UTC, from November 29 into November 30. The operator reserved
US$0.25 for each deployment, with a 20-minute cutoff to start the signed
database proof, 25 minutes to start teardown and another 35 minutes for
cleanup. Each environment was removed before the next one was staged.

| Database | Staging started (UTC) | Teardown started (UTC) | Cleanup verified (UTC) | S3 readback (bytes) | Estimated USD |
|---|---|---|---|---:|---:|
| MySQL | 11-29 23:43:32 | 11-29 23:54:48 | 11-30 00:15:06 | 297,389,056 | 0.1073 |
| PostgreSQL | 11-30 00:15:32 | 11-30 00:26:26 | 11-30 00:46:38 | 124,503,040 | 0.0918 |
| MongoDB | 11-30 00:47:05 | 11-30 00:53:48 | 11-30 01:13:46 | 397,734,400 | 0.1164 |

The three price-list estimates totaled **US$0.3155** against a combined
ceiling of **US$0.75**. They included a full-rate allowance for downloading
each archive. The shared US$5 project budget showed **US$0.016 posted**
before and after the runs. Final charges for the individual runs remain
unreconciled.

The operator verified termination of each instance and removal of its volume,
Lambda functions and URL, log groups, test IAM roles/profile, secret, endpoints,
network interfaces, VPC and dedicated S3 bucket, including object versions
and multipart uploads. An independent inventory at **01:14:07 UTC on
November 30** found zero pilot resources. Both the pilot and shared M4
Terraform states had zero managed instances and no live lock. The existing
shared state bucket retained 1,624,318 bytes of new noncurrent state and
lock versions.

## Candidate and plan SHA-256 digests

These digests identify the files used in AWS. Packaging again generates a
new TLS key and changes the fixture and executor digests. The fixture
archives containing the private keys were retired after teardown.

### MySQL

```text
14146ca412eec9110acc81a927bc50970fbf0c3468965dca782828bb1e1620b9  seed manifest
5fff80750d0aab2e7ef5fc473b8867a2ff5cb7f4bc404e8a7d438aba3a176c80  router.zip
d235d0cea95c119c0d430531b6ab3ae9dcec8b6ce2861f4194cd93ff02d23dd5  executor.zip
73aa56d0381235cd739cb9f4677eeb4c8f1e3aaea9fb688fb8579424e525e968  fixture.tar
18f345009a27f0875a57a68c41348af8400ac6b8625c4adbc4b08a38d3c77b7d  saved staging plan
2f981dd5672704744730a9f01f2594ae73489bed59dd3dfb50744f720ec6e538  saved hourly plan
```

### PostgreSQL

```text
bc643af1dddf39948af571026082b5f456d1c0cc75697c8c12fed83b58d64d4e  seed manifest
49789591c46abb64689e4bce003b75d73a6db402146e0416fa1e4b5b8de823e0  router.zip
ae037b018b67cc230e0bc0b839d119ae86f7ef07aff4c1ff7b796a3396728219  executor.zip
d074e927fd209c0475b4b267d092157a35a9cf2988df13bd6ffeff4493824e45  fixture.tar
0ac87e95db9d08f5fa11e817c836041af2ef7bec79ad2c7e435c2073543b387d  saved staging plan
0c78644ccf84a90b344fc6e3743dc03537d2e27a45b4a8eaacba56baf8c76e87  saved hourly plan
```

### MongoDB

```text
e0c746d5b8168ef627bc3304634bb0f58bc59d891629c1b9076b005a088a416a  seed manifest
59afce5d438ce137253f716b82378c27339d13a584c1d39f06f3de465e2699b9  router.zip
966f06e9b91149851ce082ab60f0eb30d755aab3fe75c4fece98e25bb42ee0ce  executor.zip
8e2e23de03598d616c1d503cb4baa87d4a3b2cb0b1b92e50b63c0331acdcdac6  fixture.tar
d1c83a05de4e9b829d7bb17cea86f1e262195ca6a9cb94b0fa8be77db702456f  saved staging plan
f58b9f1d8915e0daec0c166baa9dd831bf9d976603c7b15e563c037f376e16da  saved hourly plan
```
