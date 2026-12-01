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

Get the tarball and its `.sha256` file from the selected starter version on
[GitHub Releases](https://github.com/lilabrooks/my-local-platform/releases).
Before the first release, use a successful maintainer-dispatched **Database
MCP starter** run on `main`. Its **db-mcp-starter** Actions artifact requires
sign-in with repository read access and expires under the repository's
retention policy (90 days by default). Pull-request artifacts are review builds.

Use macOS or Linux with Go 1.27, Make, Bash, a running Docker engine with
Compose, gzip-capable `tar` and either `shasum` or `sha256sum`. For an
Actions download, unzip the ZIP first. Leave loopback ports 58432, 58306
and 58017 free. The first demo downloads Go dependencies and pinned images.

Set `STARTER_SHA256` in Bash to the **tarball** digest from the release
notes or the run's **Package the committed source** step. The companion
checksum detects corruption. Copying the expected digest from the GitHub
publication lets you also verify the downloaded pair against that source.
Run this in a fresh directory containing the tarball and checksum.

```bash
(
  set -euo pipefail
  digest=${STARTER_SHA256:?set STARTER_SHA256 to the tarball digest from GitHub}
  check=(sha256sum -c)
  if command -v shasum >/dev/null; then check=(shasum -a 256 -c); fi
  printf '%s  db-mcp-starter.tar.gz\n' "$digest" | "${check[@]}" -
  "${check[@]}" db-mcp-starter.tar.gz.sha256
  tar -xzf db-mcp-starter.tar.gz
  cd db-mcp-starter
  make demo
)
```

To repeat the demo from the verified, extracted project root, run `make demo`.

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

Team adoption is opt-in. If your approved CLI already answers the team's
questions with the required database grants, you can keep using it.
The **Choose an access path** section of `services/db-mcp/adoption.md`
in the archive covers a thin adapter for an existing service and this
reader's bounded tools across engines.

Keep the directory layout, `LICENSE`, the credential ignore rules and
`SOURCE_COMMIT` when importing the project into your team's repository.
`SOURCE_COMMIT` records the full upstream revision supplied by the packager.
Compare it with the release tag's commit or the selected run's full SHA.
Use `services/db-mcp/adoption.md` to connect your first private database.
The service README at `services/db-mcp/README.md`
describes the native grants, client configuration and scope of the AWS pilot.
Its platform-wide Make targets run in the upstream checkout. This starter's
`make demo` runs locally with the synthetic fixtures and requires no AWS account.
