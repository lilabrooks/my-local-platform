# Adopt the database MCP

Start with one engineer and one approved non-production database. Engineers
can read approved data, inspect metadata and query plans, and check their
identity. The MCP exposes no write, schema-change or administration tools.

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

## 2. Choose the runtime and prepare one private target

Run the MCP client on a trusted workstation or managed host with private
database access. It needs the binary, the catalog, a protected reader
password file and any private CA certificate. The client starts
`mlp-db-mcp` as a child process and communicates over stdin and stdout.
Go is a build dependency and Docker runs the demo fixtures. To rebuild for
the client host's OS and architecture, use a matching build host and run
these commands from either project root.

```sh
mkdir -p bin
GOWORK=off CGO_ENABLED=0 go -C services/db-mcp build -trimpath \
  -o ../../bin/mlp-db-mcp ./cmd/mlp-db-mcp
```

1. **Dataset and database owners** choose which rows and fields may reach
   the client and model. Publish those as a view. Give a dedicated reader
   only `SELECT` on that view for PostgreSQL or MySQL, or `find` on the view
   for MongoDB. [Fixture grants](../../local/bootstrap/db-mcp)
2. **The platform owner** provides private DNS, network access and TLS trust.
   Copy one target from the [example catalog](demo.toml). Set its engine,
   environment, private endpoint, database, username, views and fields.
   Set `tls = "verify"` and supply `ca_file` for a private CA. Put the reader
   password in a protected file outside Git and set `password_file` to its path.
   Relative paths resolve beside the catalog. Assign password and CA rotation.
3. **The engineer** registers a stdio server in the MCP client. Replace
   both example paths with absolute paths on the host that runs it.

```json
{
  "mcpServers": {
    "team-data": {
      "command": "/opt/team-tools/bin/mlp-db-mcp",
      "args": ["--catalog", "/etc/team-data/staging.toml"]
    }
  }
}
```

Restart the session after a catalog change. Direct stdio trusts the OS user
who controls the process and its files. `whoami` reports that local account.
Everyone using the same catalog and reader gets the same dataset access.

## 3. Prove a read and a denial

Call `whoami` and `list_targets` from the client. Count known rows with
`run_sql` or `mongo_count` and compare with the owner's answer. Request
an excluded base object and expect `refused`. With the native reader,
verify the database denies a base-data read and a write on disposable
staging data. Repeat the allowed read with an unrelated CA and verify it
fails. Keep the request IDs.
[Client query examples](README.md#connect-an-mcp-client) ·
[Private-target acceptance checks](validation/team-adoption-testing.md#qualify-one-private-target-end-to-end)

Collect the metadata-only audit from stderr. It omits query text, parameters
and results. Agree on client transcript retention because the client sees
the rows. Compare application reads and writes with and without MCP traffic.
Use the application's latency budget and the database owner's lock-wait
and connection limits to decide how many readers to admit. [Workload and capacity checks](validation/team-adoption-testing.md#protect-the-shared-application-under-load)

## 4. Add shared access when the team needs it

The signed pilot runs a stdio bridge on the client, an IAM-authenticated
Lambda router and a private database executor. One reader role counted 32 on
one EC2-hosted MySQL target. The observer saw no targets and was denied the
same query. [Personal AWS test](pilot/README.md#private-mysql-result-november-28-2026)

To extend that single-target pilot into a shared service, your team supplies
the following in its own environment.

- Map federated engineer identities to per-target grants and enforce them on
  discovery and direct requests. Place executors within the approved private
  network boundaries and give each only its target's reader secret. Keep
  executor invocation and secret access out of engineer roles.
- Test two engineers with different grants. Revoke one and verify the
  other's access still works. Assign owners for monitoring, revocation
  and rollback. Retain the previous tested artifact and catalog.
- Qualify each AWS engine and topology before enabling it. AWS-hosted
  PostgreSQL, self-hosted MongoDB, Aurora MySQL and DocumentDB each need
  their own live evidence. The catalog currently accepts non-production
  environment labels. [Topology checks](validation/team-adoption-testing.md#verify-the-selected-engine-and-hosting-topology)
  · [Revocation and response checks](validation/team-adoption-testing.md#prove-withdrawal-and-response-before-expanding-access)
