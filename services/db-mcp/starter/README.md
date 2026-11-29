# Database MCP starter

Try the read-only database MCP on local PostgreSQL, MySQL and self-hosted
MongoDB. Each engine holds 64 synthetic meter readings, 32 of them ready.

**An MCP user can only read.** The client can query approved views and
fields, inspect allowed metadata and plans, and check its identity. It has
no tool for writes, schema changes or database administration. PostgreSQL
and MySQL enforce read-only transactions and view-only grants. MongoDB
grants the reader only `find` on the approved view. The local demo operator
starts, seeds and tears down the databases with Docker and separate owner
credentials. Any separate host, database or AWS privileges belong to those
systems.

## Run the demo

Use macOS or Linux with Go 1.27, Make, Bash and a running Docker engine with
Compose. The first run downloads Go dependencies and the pinned database
images. Leave loopback ports 58432, 58306 and 58017 free. Run one demo at a
time from a freshly extracted directory.

With the archive and its companion checksum in the same directory, verify
and unpack the download.

```bash
shasum -a 256 -c db-mcp-starter.tar.gz.sha256 &&
  tar -xzf db-mcp-starter.tar.gz &&
  cd db-mcp-starter
```

Start the demo from the extracted project root.

```sh
make demo
```

The command builds the CLI, starts this directory's three disposable
databases and launches the CLI over MCP stdio. It verifies the count of 32
on each engine and uses the native reader logins to check that reading the
underlying data and writing a row or document are denied. Each engine
prints its verified count and native denials. A failed assertion or failed
cleanup exits with an error. The last line of a successful run confirms
teardown of the project containers, network, volumes and generated logins.
The binaries stay in `bin/`.

If the process is killed before cleanup, run `bin/db-mcp-fixtures -root . down`
from the same directory, followed by `bin/db-mcp-fixtures -root . verify-down`.

## Use it in your team

Keep the directory layout, `LICENSE`, the credential ignore rules and
`SOURCE_COMMIT` when importing the project into your team's repository.
`SOURCE_COMMIT` identifies the full revision in
`lilabrooks/my-local-platform`. The service README at `services/db-mcp/README.md`
describes the native grants, client configuration and scope of the AWS pilot.
Its platform-wide Make targets run in the upstream checkout. This starter's
`make demo` runs locally with the synthetic fixtures and requires no AWS account.
