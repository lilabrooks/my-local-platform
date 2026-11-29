#!/usr/bin/env bash
# Internal to the local signed rehearsal. Never included in the AWS fixture archive.
set -euo pipefail
engine=${1:?engine} name=${2:?local rehearsal container}
case "$engine" in
  postgres) port=5432 ;;
  mysql) port=3306 ;;
  mongodb) port=27017 ;;
  *) exit 2 ;;
esac
endpoint=$(docker context inspect --format '{{.Endpoints.docker.Host}}')
[[ $endpoint == unix://* && ${DOCKER_HOST:-unix://} == unix://* &&
   $name =~ ^mlp-db-mcp-test-[0-9a-f]{16}$ && $(docker port "$name" "$port/tcp") == 127.0.0.1:* ]] ||
  { echo "expected an isolated local rehearsal container" >&2; exit 2; }
scripts=$(cd "$(dirname "$0")" && pwd)
(cd "$scripts" && bash ./prepare-dataset.sh "$engine" "$name" expanded)
