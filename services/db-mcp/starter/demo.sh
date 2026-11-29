#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
export GOWORK=off

mkdir -p bin
CGO_ENABLED=0 go -C services/db-mcp build -trimpath -o ../../bin/mlp-db-mcp ./cmd/mlp-db-mcp
go -C services/db-mcp build -trimpath -o ../../bin/db-mcp-fixtures ./cmd/db-mcp-fixtures
results=$(mktemp)

cleanup() {
  local result=$?
  trap - EXIT
  rm -f "$results"
  bin/db-mcp-fixtures -root . down
  bin/db-mcp-fixtures -root . verify-down
  echo "Verified cleanup of containers, networks, volumes and generated logins."
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
bin/db-mcp-fixtures -root . up
go -C services/db-mcp test -tags=integration -count=1 -v \
  -run '^TestDemo(Stdio|NativeGrants|FixtureVolumeInventory)$' ./internal/dbmcp | tee "$results"
# go test accepts a filter that matched zero tests. Require each live check.
grep -q '^--- PASS: TestDemoStdio (' "$results"
grep -q '^--- PASS: TestDemoNativeGrants (' "$results"
grep -q '^--- PASS: TestDemoFixtureVolumeInventory (' "$results"
