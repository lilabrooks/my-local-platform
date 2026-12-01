# Adopt the database MCP

**Draft.** The standalone runtime instructions are awaiting a test in a
fresh Claude Code workspace against all three local databases.
[Standalone client trial (#233)](https://github.com/lilabrooks/my-local-platform/issues/233)

## Choose an access path

**Team adoption is opt-in.** Keep the CLI when an engineer or shell-capable
assistant can already answer its recurring question with the right database
and environment grants. That includes teams using AWS sign-in with `psql`,
`mysql` or `mongosh`, and teams with a constrained internal command that
returns structured results. If the existing path works, you can stop here.

MCP lets compatible clients discover named tools and their input schemas
and invoke them. The service behind a tool must authorize the caller, and
the database must enforce the reader's grants. A team can expose an existing
service with a thin MCP adapter or use the reader in this repository.
[MCP tool discovery and invocation](https://modelcontextprotocol.io/specification/2025-11-25/server/tools)

### A support assistant cannot run the team's reporting command

Support asks “How many imports are stuck in staging?” An internal report
already returns the count and enforces each engineer's grants. The approved
chat client can call remote MCP tools but cannot launch the reporting CLI.
Expose just that report through an adapter. The client needs a reachable
endpoint and sign-in, the report service needs the verified caller's
identity, and the data owner must approve sending the result to that client.

A support engineer should get the same staging count as the report without
asking a colleague to run it. The service should attribute that read to the
engineer and deny a colleague without the staging grant even when they name
staging explicitly.

### An on-call assistant needs less access than its engineer

An engineer investigating stalled deliveries can read raw events. Their
assistant should see delivery state and timestamps while customer notes
stay private. A shell-capable assistant with an isolated, view-only CLI
identity can already do that. If the team wants the incident client to
offer named read tools while keeping the shell and database login out of
that session, give it an MCP tool backed by the existing broker or use
the `db-mcp` reader for bounded filters and counts.

Give the executor a native reader for just that view and keep broader
credentials out of the assistant's runtime. If only a count may leave the
database, expose a fixed report or a view containing just the approved
aggregate. A row cap still allows paging. In the incident handoff, the
assistant should give the right affected count. A request for the raw
events should be denied before any customer notes reach the assistant.
[Read boundaries and paging](README.md#how-access-works)

### Two clients maintain the same queries across different engines

An IDE assistant and an operations bot each have code for querying PostgreSQL
readings at one site and MongoDB readings at another. If both can already
call one maintained CLI, keep it. If both consume MCP and their owners are
maintaining separate database integrations, give them the same tools.
Use an adapter for an existing report. Consider the `db-mcp` reader when
users also need to discover views, filter data or group counts.

Agree on what a “ready” reading means at each site. Map the approved
fields per engine and assign someone to maintain the tool schemas and
drivers. The reader uses `run_sql` on SQL targets and `mongo_count`
for the MongoDB count. Try the second client with the same tool definitions.
Can it identify the right target and return the owner's known count for each
site without adding a client-specific database driver or query wrapper?
[Supported operations and examples](README.md#connect-an-mcp-client)

### A shared assistant must follow changing on-call grants

One engineer temporarily covers two environments while a colleague covers
one. The CLI already follows the on-call rotation. Both engineers also
work in an incident-room assistant that discovers targets through tools.
A catalog distributed to both laptops would give them the same target
list. Expose the CLI's existing grant decisions through the assistant's
MCP tools so the service checks the signed-in engineer on each discovery
and read. If the assistant can safely run the same CLI as each engineer,
the CLI can serve this case too.

The service needs a trusted individual identity, a current source of target
grants, an agreed revocation interval and an audit that identifies whose
request reached which target. Deliver replies privately if a room member
lacks access to the returned data. Withdraw one grant during an open
session. After the agreed interval the target should disappear from that
engineer's discovery and a directly named read should be denied. A peer
who keeps the grant should still be able to read it.
[Shared access and revocation checks](validation/team-adoption-testing.md#prove-withdrawal-and-response-before-expanding-access)

**Available today.** Claude Code can launch `mlp-db-mcp` over stdio with a
local catalog and reader. It can also launch the bridge that signs requests
to the AWS pilot. The pilot verified one target per deployment, native
denials and matching native and signed counts on private EC2 fixtures for
all three engines. The executor held the reader password. Direct stdio
trusts the local user who controls the process and its files.
[Pilot results](validation/2026-11-29-expanded-aws-pilot.md#identity-access-and-audit)

**Planned shared endpoint.** A hosted client's Streamable HTTP `/mcp`
endpoint with team sign-in and individual, revocable grants still needs
implementation and qualification in the team's environment. If you choose
the reader, start with one engineer and one approved non-production
database.
[Shared endpoint plan (#231)](https://github.com/lilabrooks/my-local-platform/issues/231) ·
[AWS hosting decision (#232)](https://github.com/lilabrooks/my-local-platform/issues/232)

## 1. Run the demo in your own workspace

Choose one starting point. Both work outside my-local-platform.

- **Try the starter.** Verify the tarball against the published SHA-256 and
  companion checksum, then run `make demo` in the extracted directory.
  Keep `SOURCE_COMMIT` and the digest. [Starter download instructions](README.md#download-the-standalone-starter)
- **Start from source.** Use the [four-path import and test commands](validation/team-adoption-testing.md#establish-the-candidate-and-the-stopping-conditions)
  in an empty Git repository. They copy `LICENSE`, `services/db-mcp`,
  `local/docker-compose.db-mcp.yml` and `local/bootstrap/db-mcp` at a
  reviewed commit. Keep the layout, credential ignore rules and `UPSTREAM_COMMIT`.

The starter uses macOS or Linux, Go 1.27, Bash, Make, Docker with Compose
and the archive tools in the download instructions. Leave loopback ports
58432, 58306 and 58017 free. PostgreSQL, MySQL and MongoDB should each report
**32 ready readings out of 64** and native denials for a base-data read and a
write. The demo removes its fixtures and passwords and leaves the executable
in `bin/`.

To try the fixtures interactively, follow the [Claude Code examples](claude-code-examples.md).

## 2. Choose the runtime and prepare one private target

For a direct `--catalog` trial, run the MCP client on a trusted workstation
or managed host with private database access. It needs the binary, the
catalog, a protected reader password file and any private CA certificate.
The client starts `mlp-db-mcp` as a child process and communicates over
stdin and stdout.
Go is a build dependency and Docker runs the demo fixtures. To rebuild for
the client host's OS and architecture, use a matching build host and run
these commands from either project root.

```sh
mkdir -p bin
GOWORK=off CGO_ENABLED=0 go -C services/db-mcp build -trimpath \
  -o ../../bin/mlp-db-mcp ./cmd/mlp-db-mcp
```

1. **Dataset and database owners** choose which rows and fields may reach
   the client and model. Publish those as a view. Give a dedicated trial reader
   only `SELECT` on that view for PostgreSQL or MySQL, or `find` on the view
   for MongoDB. [Fixture grants](../../local/bootstrap/db-mcp)
2. **The platform owner** provides private DNS, network access and TLS trust.
   Copy one target from the [example catalog](demo.toml). Set its engine,
   environment, private endpoint, database, username, views and fields.
   Set `tls = "verify"` and supply `ca_file` for a private CA. Put the reader
   password in a protected file outside Git and set `password_file` to its path.
   Relative paths resolve beside the catalog. Assign password and CA rotation.
3. **The engineer** registers the executable in Claude Code. Run this command
   from the project where you'll use it. Replace both paths with absolute
   paths on the machine running Claude Code. [Claude Code MCP setup](https://code.claude.com/docs/en/mcp)

```sh
claude mcp add-json --scope local team-data '{
  "type": "stdio",
  "command": "/opt/team-tools/bin/mlp-db-mcp",
  "args": ["--catalog", "/etc/team-data/staging.toml"]
}'
```

Ask Claude to use `team-data` to list the targets. Each name returned by
`list_targets` identifies one catalog entry. Use your team's target and
view names for a private trial.

To try the same flow on the demo first, start its fixtures from the starter
or project root and leave them running. Then register a separate server
whose catalog is the demo's `services/db-mcp/demo.toml`. Its relative
`password_file` entries point at the passwords the fixtures write under
`local/tmp/db-mcp`. Use absolute paths in the registration.

```sh
GOWORK=off go -C services/db-mcp run ./cmd/db-mcp-fixtures -root ../.. up
claude mcp add-json --scope local team-demo '{
  "type": "stdio",
  "command": "/absolute/path/to/project/bin/mlp-db-mcp",
  "args": ["--catalog", "/absolute/path/to/project/services/db-mcp/demo.toml"]
}'
```

Ask “How many readings are ready on `demo-postgres`?” Claude can call
`list_databases` on that target, then pass `demo-postgres` and `meter_demo`
to `run_sql`. The executable looks up the host and reader in the catalog and
queries the approved `public.readings` view on PostgreSQL at
`127.0.0.1:58432`. When you're done, run `claude mcp remove --scope local
team-demo`, then the fixture command with `down` and then `verify-down`.

Restart the session after a catalog change. Direct stdio trusts the OS user
who controls the process and its files. `whoami` reports that local account.
Everyone using the same catalog and reader gets the same dataset access.

## 3. Prove a read and a denial

Call `whoami` and `list_targets` from the client. Count known rows with
`run_sql` or `mongo_count` and compare with the owner's answer. Request
an excluded base object and expect `refused`. With the native reader,
verify the database denies a base-data read and a write on disposable
staging data. Start a fresh client for each TLS check. Repeat the allowed
read with an unrelated CA. Then use the trusted CA and a hostname absent
from the server certificate that resolves to the same reachable database.
Both reads must fail. Restore the trusted hostname and CA and confirm the
known count succeeds again. Keep the request IDs.
[Client query examples](README.md#connect-an-mcp-client) ·
[Private-target acceptance checks](validation/team-adoption-testing.md#qualify-one-private-target-end-to-end)

Collect the metadata-only audit from the server's stderr. It omits query
text, parameters and results. An MCP client may capture, forward or ignore
a stdio server's stderr, so register a small wrapper that appends it to a
private file. Use the wrapper's path as the `command` in the registration.
A file keeps accepting receipts. An unread pipe fills, and then the server
withholds results. [MCP stdio transport](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#stdio) ·
[When the audit stops reading](README.md#when-the-audit-destination-stops-reading)

```sh
#!/usr/bin/env bash
set -euo pipefail
umask 077
exec /opt/team-tools/bin/mlp-db-mcp --catalog /etc/team-data/staging.toml \
  2>>"$HOME/team-data-audit.log"
```

Agree on client transcript retention because the client sees
the rows. Compare application reads and writes with and without MCP traffic.
Use the application's latency budget and the database owner's lock-wait
and connection limits to decide how many readers to admit. [Workload and capacity checks](validation/team-adoption-testing.md#protect-the-shared-application-under-load)

### Close the private trial

Stop the trial MCP process to close its database sessions. Have the database
owner revoke the trial reader's access to the approved view. Before removing
its password file, open a fresh native session as that reader and verify the
formerly allowed read is denied. Remove the trial's MCP server registration,
catalog entry and dedicated password file. Retire any login, view or network
exception created exclusively for the trial.

## 4. Add shared access when the team needs it

In the signed AWS pilot, Claude Code starts the same executable over stdio.
The platform team can build it once per OS and CPU architecture and
distribute it on managed laptops or in a development image. The team gives
the engineer the router's HTTPS Lambda Function URL and the ARN of the
pilot's reader role. Each deployment serves one target. The team sets `PILOT_ENGINE`
and the private executor's `DATABASE_HOST`. The executor retrieves the
database reader's password from Secrets Manager. [How the signed bridge works](architecture.md#follow-the-signed-aws-pilot)

Replace the executable path, URL and profile below with the values for
your deployment. The router accepts only sessions of the pilot's reader
and observer roles, so `team-reader` must assume the reader role. Set its
`role_arn` to the reader ARN from the `caller_roles` output and its
`source_profile` to the profile you sign in with. A fixed
`role_session_name` puts your name in the router's audit records.

```ini
[profile team-reader]
role_arn = arn:aws:iam::<account-id>:role/mlp-db-mcp-reader
source_profile = team-sso
role_session_name = <your-user-name>
```

Sign in with the source profile, for example `aws sso login --profile team-sso`.
An IAM Identity Center profile used directly signs in as its own
permission-set role, and the pilot returns HTTP 403. As deployed, both
roles trust only the pilot's `operator_arn`. To let another engineer use
the pilot, add their principal to that trust policy. The bridge requires
`MLP_USE_REAL_AWS=1` in its environment.
[Role profiles](https://docs.aws.amazon.com/cli/latest/userguide/cli-configure-role.html) ·
[AWS CLI sign-in](https://docs.aws.amazon.com/cli/latest/userguide/cli-configure-sso.html)

```sh
claude mcp add-json --scope local team-aws '{
  "type": "stdio",
  "command": "/opt/team-tools/bin/mlp-db-mcp",
  "args": ["--aws-url", "https://<url-id>.lambda-url.<region>.on.aws"],
  "env": {
    "AWS_PROFILE": "team-reader",
    "MLP_USE_REAL_AWS": "1"
  }
}'
```

Ask Claude to use `team-aws` to list the targets. On a PostgreSQL pilot,
the router returns `pilot-postgres` to the reader and an empty list to the
observer. For a count of ready readings, Claude can call `list_databases`
on `pilot-postgres`, then pass that target and `meter_demo` to `run_sql`.
The bridge signs each call with the engineer's AWS credentials. The router
checks the role and target before the executor queries the `readings` view.

In the signed local rehearsal, the reader counted 32
ready readings out of 64 and the observer was denied on MySQL, PostgreSQL
and self-hosted MongoDB.
[Local signed results](https://github.com/lilabrooks/my-local-platform/blob/3ac4b960c0004fdd76064aae57b6cb8f39472fec/services/db-mcp/validation/2026-11-29-signed-pilot-engines.md)

On November 29, 2026, the signed reader and observer ran against MySQL,
PostgreSQL and self-hosted MongoDB on EC2 at `9dafb21`, one target per
deployment. On each, a native reader verified 64 initial records. After the
fixture owner added 131,072, the MCP counted 131,136 total and 32 ready.
The observer saw no targets and its query stopped at the router. All three
deployments were removed. If you will deploy the standalone 64-record
package on AWS, verify its signed total there. Its existing signed evidence
is local. [Expanded AWS results](validation/2026-11-29-expanded-aws-pilot.md)

If your team already runs the database, keep it on its current host. The
pilot Terraform provisions and seeds a disposable EC2 instance. To use
an existing endpoint, adapt the executor's target configuration, private
DNS and routing, TLS trust, reader secret and native view grants. Lambda
can run the router and executor in this setup without a dedicated EC2
instance or an EKS cluster for the MCP.
[Lambda connectivity to a VPC](https://docs.aws.amazon.com/lambda/latest/dg/configuration-vpc.html)

For your trial, have the dataset owner supply a known total and a filtered
count for the team's staging view. Check both through the signed client,
then use the observer to request that same target by name. Match each
allowed read across router and executor logs. Check that the observer's
denial appears only at the router.

To extend that single-target pilot into a shared service, your team supplies
the following in its own environment.

- Map federated engineer identities to per-target grants and enforce them on
  discovery and direct requests. Place executors within the approved private
  network boundaries and give each only its target's reader secret. Keep
  executor invocation and secret access out of engineer roles.
- Test two engineers with different grants. Revoke one and verify the
  other's access still works. Assign owners for monitoring, revocation
  and rollback. Retain the previous tested artifact and catalog.
- Before setting concurrency or buying more CPU, compare the application's
  reads and writes with and without representative MCP traffic. The pilot
  used one authorized reader and its native checks ran before the timed
  signed reads. Qualify cold starts separately if recovery has a latency target.
  [Staging workload and capacity checks](validation/team-adoption-testing.md#protect-the-shared-application-under-load)
- Qualify each AWS engine and topology on the team's own endpoint before
  enabling it. Aurora MySQL and DocumentDB each need separate compatibility
  evidence. The catalog currently accepts non-production
  environment labels. [Topology checks](validation/team-adoption-testing.md#verify-the-selected-engine-and-hosting-topology)
  · [Revocation and response checks](validation/team-adoption-testing.md#prove-withdrawal-and-response-before-expanding-access)
