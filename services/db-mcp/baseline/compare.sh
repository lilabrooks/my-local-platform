#!/usr/bin/env bash
# Run from a Git checkout with Go, Docker Compose, jq and shasum installed.
set -euo pipefail
if [[ $# -lt 3 || $# -gt 4 ]]; then
  echo "usage: bash services/db-mcp/baseline/compare.sh BASELINE_REF COMPARISON_REF NEW_OUTPUT_DIR [legacy|pooled]" >&2
  exit 2
fi
repo=$(git rev-parse --show-toplevel)
before=$(git rev-parse --verify --end-of-options "$1^{commit}")
after=$(git rev-parse --verify --end-of-options "$2^{commit}")
output=$3
policy=${4:-legacy}
case "$policy" in legacy|pooled) ;; *) echo "choose legacy or pooled for the comparison binary" >&2; exit 2 ;; esac
harness=$(git -C "$repo" rev-parse HEAD)
if [[ -n $(git -C "$repo" status --porcelain --untracked-files=all -- services/db-mcp) ]]; then
  echo "commit the service and harness sources before recording the comparison" >&2
  exit 2
fi
if [[ -e "$output" || -L "$output" ]]; then
  echo "choose a new output directory" >&2
  exit 2
fi
work=$(mktemp -d "${TMPDIR:-/tmp}/mlp-local-baseline.XXXXXXXX")
work=$(cd "$work" && pwd -P)
fixture="$work/comparison"
project="mlp-db-mcp-$(printf '%s' "$fixture" | shasum -a 256 | cut -c1-10)"
started=false
remove_fixtures() {
  make -C "$fixture" db-mcp-down || return 1
  local kind remaining
  for kind in container volume network; do
    if [[ "$kind" == container ]]; then
      remaining=$(docker container ls -aq --filter "label=com.docker.compose.project=$project") || return 1
    else
      remaining=$(docker "$kind" ls -q --filter "label=com.docker.compose.project=$project") || return 1
    fi
    [[ -z "$remaining" ]] || { echo "remaining $project $kind" >&2; return 1; }
  done
  local login
  for login in pg-owner pg-reader my-owner my-reader mg-owner mg-reader; do
    [[ ! -e "$fixture/local/tmp/db-mcp/$login" ]] || return 1
  done
  started=false
}
cleanup() {
  if [[ $started == true ]] && ! remove_fixtures; then
    echo "fixture cleanup needs inspection in $work" >&2
    exit 1
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir "$work/reports"
for name in baseline comparison; do
  rev=$before
  if [[ "$name" == comparison ]]; then rev=$after; fi
  src="$work/$name"
  mkdir "$src"
  git -C "$repo" archive "$rev" -- Makefile services/db-mcp local/docker-compose.db-mcp.yml local/bootstrap/db-mcp |
    tar -x -C "$src"
  CGO_ENABLED=0 go -C "$src/services/db-mcp" build -trimpath -buildvcs=false -o "$src/mlp-db-mcp" ./cmd/mlp-db-mcp
done
# Only this newly generated checkout owns this Compose project and its volumes.
started=true
make -C "$fixture" db-mcp-up
docker exec -i "$project-postgres-1" psql -X -v ON_ERROR_STOP=1 -U postgres -d meter_demo < "$repo/services/db-mcp/baseline/quota.sql"
for service in postgres mysql mongo; do
  container="$project-$service-1"
  docker update --cpus 2 --memory 1g --memory-swap 1g "$container" >/dev/null
  docker inspect --format '{"image":{{json .Config.Image}},"image_id":{{json .Image}},"nanocpus":{{.HostConfig.NanoCpus}},"memory":{{.HostConfig.Memory}},"service":{{json (index .Config.Labels "com.docker.compose.service")}}}' "$container"
done > "$work/images.ndjson"
jq -se 'length==3 and all(.[]; .nanocpus==2000000000 and .memory==1073741824)' "$work/images.ndjson" >/dev/null
jq -sn --arg fixture "$after" --arg harness "$harness" --arg policy "$policy" \
  --arg quota_sha "$(shasum -a 256 "$repo/services/db-mcp/baseline/quota.sql" | cut -d' ' -f1)" \
  --arg seeds "$(git -C "$repo" rev-parse "$after:local/bootstrap/db-mcp")" \
  --arg vm "$(docker info --format '{{.OSType}}/{{.Architecture}} {{.NCPU}} CPUs {{.MemTotal}} bytes')" \
  --slurpfile images "$work/images.ndjson" '{fixture_revision:$fixture,seed_tree:$seeds,quota_fixture_sha256:$quota_sha,harness_revision:$harness,harness_sources_clean:true,comparison_policy:$policy,max_in_flight:8,per_target:4,docker:$vm,images:$images}' >"$work/reports/topology.json"
# Historical native SQL guard tests locate reader credentials relative to their source.
ln -s "$fixture/local/tmp" "$work/baseline/local/tmp"
for name in baseline comparison; do
  rev=$before
  if [[ "$name" == comparison ]]; then rev=$after; fi
  src="$work/$name"
  expected=legacy
  if [[ $name == comparison ]]; then expected=$policy; fi
  DB_MCP_MAX_IN_FLIGHT=8 DB_MCP_POOL_SIZE=4 DB_MCP_BASELINE_POLICY="$expected" \
    DB_MCP_BASELINE_BINARY="$src/mlp-db-mcp" DB_MCP_BASELINE_ROOT="$fixture" \
    DB_MCP_BASELINE_OUTPUT="$work/reports/$name.json" DB_MCP_BASELINE_REVISION="$rev" \
    go -C "$repo/services/db-mcp" test -tags=integration -count=1 -timeout=3m -v -run '^TestLocalLoadBaseline$' ./internal/dbmcp
  go -C "$src/services/db-mcp" test -tags=integration -count=1 -timeout=2m -json \
    -run '^TestDemoSQLTransactionGuards$' ./internal/dbmcp >"$work/native-$name.jsonl" || {
      jq -r 'select(.Action=="output")|.Output' "$work/native-$name.jsonl" >&2
      exit 1
    }
  jq -se '[.[]|select(.Action=="output" and (.Output|contains("server query gone after"))) |
    {test:.Test,server_gone_after:(.Output|capture("server query gone after (?<time>[^\\s]+)").time)}] |
    if length==2 then . else error("expected two native cancellation observations") end' \
    "$work/native-$name.jsonl" >"$work/reports/$name-sql-cancellation.json"
done
remove_fixtures
mkdir "$output"
cp "$work/reports/"*.json "$output/"
echo "verified fixture cleanup; reports in $output"
