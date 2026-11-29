#!/usr/bin/env bash
# bash services/db-mcp/scale/run.sh NEW_OUTPUT_DIRECTORY
set -euo pipefail
umask 077
[[ $# == 1 && -n $1 ]] || { echo "choose one new output directory" >&2; exit 2; }
# Reserve the pathname before provisioning. Two runs cannot share a destination.
mkdir -- "$1" || { echo "choose a new output directory under an existing parent" >&2; exit 2; }
output=$(cd -- "$1" && pwd -P)
repo=$(git rev-parse --show-toplevel)
head=$(git -C "$repo" rev-parse HEAD)
if [[ -n $(git -C "$repo" status --porcelain -- services/db-mcp local/bootstrap/db-mcp local/docker-compose.db-mcp.yml) ]]; then
  echo "commit the service, fixtures and harness before recording a run" >&2; exit 2
fi
endpoint=$(docker context inspect --format '{{.Endpoints.docker.Host}}')
[[ $endpoint == unix://* && ${DOCKER_HOST:-unix://} == unix://* ]] || { echo "use a local Docker socket" >&2; exit 2; }
work=$(mktemp -d "${TMPDIR:-/tmp}/mlp-scale.XXXXXXXX")
project="mlp-scale-$(basename "$work" | shasum -a 256 | cut -c1-12)"
compose=(docker compose --env-file "$work/compose.env" -p "$project" -f "$repo/local/docker-compose.db-mcp.yml" -f "$repo/services/db-mcp/scale/compose.yml")
started=false
cleanup() {
  if [[ $started == true ]]; then
    "${compose[@]}" down --volumes --timeout 15 || return 1
    local kind remaining
    for kind in container volume network; do
      if [[ $kind == container ]]; then
        remaining=$(docker container ls -aq --filter "label=com.docker.compose.project=$project") || return 1
      else
        remaining=$(docker "$kind" ls -q --filter "label=com.docker.compose.project=$project") || return 1
      fi
      [[ -z $remaining ]] || { echo "remaining $project $kind" >&2; return 1; }
    done
    started=false
  fi
}
on_exit() {
  if ! cleanup; then echo "inspect $project and $work before retrying cleanup" >&2; exit 1; fi
  rm -rf -- "$work"
}
trap on_exit EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
for login in pg-owner pg-reader my-owner my-reader mg-owner mg-reader; do
  key="METER_$(printf '%s' "$login" | tr '[:lower:]-' '[:upper:]_')"
  openssl rand -hex 24 >"$work/$login"
  # Keep Compose interpolation credentials out of the Go and MCP environments.
  unset "$key"
  printf '%s=%s\n' "$key" "$(cat "$work/$login")" >>"$work/compose.env"
done
CGO_ENABLED=0 go -C "$repo/services/db-mcp" build -trimpath -o "$work/mlp-db-mcp" ./cmd/mlp-db-mcp
started=true
"${compose[@]}" up --wait --wait-timeout 240 -d
for item in postgres:5432 mysql:3306 mongo:27017; do
  service=${item%:*}
  address=$("${compose[@]}" port "$service" "${item#*:}")
  [[ $address =~ ^127\.0\.0\.1:([0-9]+)$ ]] || { echo "fixture port must be loopback" >&2; exit 1; }
  printf '%s\n' "${BASH_REMATCH[1]}" >"$work/$service.port"
  container=$("${compose[@]}" ps -q "$service")
  printf '%s\n' "$container" >"$work/$service.container"
  docker inspect --format '{"service":{{json (index .Config.Labels "com.docker.compose.service")}},"image":{{json .Config.Image}},"image_id":{{json .Image}},"nanocpus":{{.HostConfig.NanoCpus}},"memory_bytes":{{.HostConfig.Memory}},"swap_limit_including_memory_bytes":{{.HostConfig.MemorySwap}}}' "$container" >>"$work/images.jsonl"
done
jq -se 'length==3 and all(.[]; .nanocpus==2000000000 and .memory_bytes==1073741824 and .swap_limit_including_memory_bytes==1073741824)' "$work/images.jsonl" >/dev/null
start=$(date -u +%FT%TZ)
DB_MCP_SCALE_WORK="$work" DB_MCP_SCALE_OBSERVATIONS="$output/observations.partial.jsonl" \
  go -C "$repo/services/db-mcp" test -tags=integration -count=1 -timeout=3m -v -run '^TestLocalScaleComparison$' ./internal/dbmcp
end=$(date -u +%FT%TZ)
cleanup
go_version=$(go version)
docker_vm=$(docker info --format '{{.OSType}}/{{.Architecture}} {{.NCPU}} CPUs {{.MemTotal}} bytes')
jq -n --arg revision "$head" --arg start "$start" --arg end "$end" \
  --arg go "$go_version" --arg vm "$docker_vm" \
  --slurpfile images "$work/images.jsonl" \
  '{revision:$revision,go:$go,docker_vm:$vm,images:$images,start_utc:$start,end_utc:$end,remaining_project_containers:0,remaining_project_volumes:0,remaining_project_networks:0}' >"$output/topology.partial.json"
mv -- "$output/observations.partial.jsonl" "$output/observations.jsonl"
# The final topology is the completion marker after both the workload and cleanup.
mv -- "$output/topology.partial.json" "$output/topology.json"
echo "Verified cleanup of $project. Results in $output."
