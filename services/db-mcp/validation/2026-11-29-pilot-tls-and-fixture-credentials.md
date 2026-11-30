# Pilot engine selection, fixture credentials and TLS recovery, November 29, 2026

Each packaged database returned 32 ready readings from the default 64 rows or
documents. Both signed transports returned `unavailable` with an unrelated CA,
then returned 32 with the original CA. With that trusted CA still configured,
both transports returned `unavailable` for an uncertified hostname and
recovered 32 when the certified address was restored.

| Database | Fixture archive bytes | SHA-256 of this run's fixture.tar |
|---|---:|---|
| MySQL 26.10.0 | 297,366,016 | `d34d97d889354c5f86088a5872cad97c9a914ffe68fb8c0d744b332b3e05324d` |
| PostgreSQL 19.0 | 124,481,024 | `2187e061ecb02cf9e2882f4965f9fe019232d1430944dea3938d81795d5c050b` |
| MongoDB 9.0.8, standalone | 397,712,384 | `0e9a2e13fe3d6720a28c25126de1c8dc6d1c71d4ffc8eb5b1de3287c4f80019e` |

The hashes identify local working-tree archives produced before the TLS and
credential changes were committed. The retained receipts include the archive
hashes and omit the source SHA.

The harness checked that the alias reached the same loopback IP and port
as the certified address. On the host, OpenSSL 4.1.0 connected to each
running database, verified the presented certificate against its IP, and
reported `hostname mismatch` for the alias. Executed reads matched between
the router and executor by request ID, role, tool and outcome. Direct observer
and cross-target requests produced only a router denial and stopped before
another credential lookup. The native reader's base-data
read and write probes failed for lack of permission on all three engines.
[Signed checks](../internal/pilot/packaged_test.go)

The MySQL fixture checked Linux ownership and mode `0400` on each password
and the source private key (`root:root`), and on the working key
(`mysql:mysql`). UID 65534 could read none of those four files. PostgreSQL
and MongoDB also checked the root ownership and `0400` mode of their
imported secrets and denied UID 65534 access to the working private key.
The pinned MySQL entrypoint reads both password files during startup and
exports their values into the server process environment. The UID check
above measures access to files. The MCP connects as the view-only reader.

On PostgreSQL, the one-time seed process read the password, removed its
short-lived copy and passed it to the seed SQL. The running postmaster's
environment contained `PGDATA` and omitted `METER_READER`, both after
initialization and after a container restart. The native reader counted 32
over verified TLS after each start. The same variable-name probe found
`METER_READER` in the postmaster started with the prior fixture script at
`3ac4b96`. The probe read the PID from `postmaster.pid` and examined only
variable names in the checks and their output.
[PostgreSQL bootstrap and probe](../pilot/postgres-container.sh)

Run these commands from the repository root. Each rehearsal created a fresh
CA, bound a random host port, ran the in-process test with the Go race
detector, then ran the compiled Linux stdio bridge against the same database.
All three removed their container, anonymous volumes, imported image tag and
temporary files. The module race suite and offline audit checks passed too.

```sh
PILOT_ENGINE=mysql make db-mcp-pilot-test
PILOT_ENGINE=postgres make db-mcp-pilot-test
PILOT_ENGINE=mongodb make db-mcp-pilot-test
make db-mcp-test
```

## Check the engine before provisioning

Terraform 1.17.2 and AWS provider 6.74.0 produced a saved identity-stage
plan for a freshly rehearsed PostgreSQL archive. The disposable stack used
local state, dummy credentials and loopback-only endpoints. The checker
accepted `postgres` and rejected `mysql` against the same plan and files.
On first creation the provider marked the router environment map unknown.
The receipt used the engine from the Terraform input assigned to that map.
[Tested plan checker](https://github.com/lilabrooks/my-local-platform/blob/9444858cfd6ae2736ad81d1e2ff78e8a565fbef5/scripts/check-db-mcp-pilot-plan.py)

For the hourly stage, a separate mocked plan still had a computed secret
ARN and EC2 bootstrap. The checker rejected an unstaged S3 object. It
accepted the same projection after supplying a simulated prior object
version and a no-change object action. The later [three-engine AWS pilot](2026-11-29-expanded-aws-pilot.md)
exercised the hourly deployment with staged objects. Run the offline
regressions from the upstream checkout.

```sh
python3 -m unittest discover -s scripts/tests -p test_db_mcp_pilot_plan.py
make terraform-check TERRAFORM_STACKS=infra/terraform/envs/db-mcp-pilot
```

This revision exercised the signed router and executor locally with fixture
credentials. A later revision, `9dafb21`, exercised IAM, Lambda, Secrets
Manager, VPC networking and CloudWatch on all three expanded EC2 fixtures.
[Initial three-engine rehearsal](2026-11-29-signed-pilot-engines.md) ·
[Expanded AWS results](2026-11-29-expanded-aws-pilot.md)
