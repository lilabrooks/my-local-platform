# Local signed pilot rehearsal, November 29, 2026

The signed reader counted 32 ready readings out of 64 on each engine. The
observer saw an empty target list and received `denied` when it named the
reader's target. Each run selected one engine and one native reader.

| Packaged database | MCP tool | Result | Fixture archive bytes | SHA-256 of the rehearsed fixture.tar |
|---|---|---|---:|---|
| PostgreSQL 19.0 | `run_sql` | `[[32]]` | 124,479,488 | `f3e5dcda4edd2a85ea928b25dc9fdf77f56db2fde1ea54c61288712bc15372a7` |
| MongoDB 9.0.8, standalone | `mongo_count` | `32` | 397,712,384 | `3a261a6a20ca820960364b1b7bb0dd0e9238278e9086a12d676166473e0b7205` |
| MySQL 26.10.0 | `run_sql` | `[[32]]` | 297,364,992 | `e53bac461cef139f46dbb124347d382e42f705e330cb88212897b90e7aa2e378` |

These hashes identify archives built from the local working tree before the
initial three-engine implementation commit. The retained receipts record the
archive hashes and omit the Git revision. Repackaging generates fresh TLS keys.

## Reproduce the run

From the repository root, run these commands on separate lines. The host
used Go 1.27.4 on macOS arm64, Docker Engine 29.9.3 on Linux arm64 with
amd64 emulation, and Terraform 1.17.2. The packager selected each Linux
amd64 image from the [pinned Compose digests](../../../local/docker-compose.db-mcp.yml).
New packages contain fresh disposable TLS keys and have their own hashes.

```sh
PILOT_ENGINE=postgres make db-mcp-pilot-test
PILOT_ENGINE=mongodb make db-mcp-pilot-test
PILOT_ENGINE=mysql make db-mcp-pilot-test
make db-mcp-test
make terraform-check TERRAFORM_STACKS=infra/terraform/envs/db-mcp-pilot
```

The rehearsal loaded the image from each archive and compared its CA with
the one shipped in the executor ZIP. It seeded the database, checked a
native TLS read and tried a base-data read and a zero-row or no-match write
with the native reader. All six excluded operations failed for lack of
permission. PostgreSQL also rejected an unrelated OS user on its local
bootstrap socket. In both new fixtures an unrelated container UID could
read neither the credential files nor the server's private key.

Each archive passed two signed tests. The first connected the Go client
and MCP server in process with the race detector enabled. The second
launched the compiled Linux `mlp-db-mcp --aws-url` over stdio. Its synthetic
Lambda function hostname resolved only to container loopback, where a
test HTTPS server verified SigV4 with fixture credentials and supplied
the IAM event to the production router. The router called the production
executor handler. Its credential lookup read the generated local password.
Both tests used the real database driver and checked the following outcomes.

- The two `whoami` calls returned their respective role sessions. Discovery
  showed only the deployment's target to the reader and none to the observer.
- The entitled read succeeded. The observer's direct query and the
  reader's query on another engine's target stopped before another secret
  lookup. Those two request IDs appeared only at the router.
- The catalog refused a base-data query. With the test catalog deliberately
  allowing that same object, the native grant denied the read. Substituting
  an unrelated CA made the approved query return `unavailable`.
- Router and executor audit records matched the caller, operation and
  outcome by request ID. The checks rejected duplicate receipts and query
  values or the known result in the logs.
- Teardown removed each container, its anonymous volumes, the imported
  rehearsal tag and temporary credentials. Docker reported no remaining
  container or captured volume for the run.

The module race tests and the offline CloudWatch receipt tests passed. All
nine Terraform provider-mocked plans passed, including the default MySQL
path, both new private ports, a selected PostgreSQL router and rejection
of an unknown engine. [Signed checks](../internal/pilot/packaged_test.go) ·
[Terraform contracts](https://github.com/lilabrooks/my-local-platform/blob/4617c73a581bd7587fee9a638d7b8b63965b822a/infra/terraform/envs/db-mcp-pilot/tests/pilot.tftest.hcl)

## Before a personal AWS run

The November 28 private MySQL deployment was the live baseline when these
local tests ran. Later on November 29, the expanded fixtures passed on all
three private EC2 engines at `9dafb21`. The separate signed 64-record AWS
runs at that commit were deferred. [Expanded AWS results](2026-11-29-expanded-aws-pilot.md)
The local rehearsal exercised the handlers in a test process.
AWS must establish IAM enforcement, Lambda invocation and capacity, the
private network route, Secrets Manager access, CloudWatch delivery and
service-native teardown. Keep one engine per deployment. Record its actual
AMI, archive and S3 readback size, first ready signal, signed count, denial
and final cloud inventory. Price that candidate and obtain its budget
and teardown window. Replicas, failover, Aurora and DocumentDB require
their own topology and evidence. [Three-engine live pilot](../pilot/README.md#three-engine-live-pilot) ·
[Personal pilot follow-ups](https://github.com/lilabrooks/my-local-platform/issues/196#issuecomment-7248104032)
