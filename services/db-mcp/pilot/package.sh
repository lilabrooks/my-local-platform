#!/usr/bin/env bash
# Package Lambda binaries locally. 'hourly' also prepares the selected private
# fixture and a matching executor ZIP. Nothing in this file contacts AWS.
set -euo pipefail
umask 077
root=$(cd "$(dirname "$0")/../../.." && pwd)
mode=${1:-identity}
out=${2:?supply a new private output directory}
[[ $mode == identity || $mode == hourly ]]
engine=${PILOT_ENGINE:-mysql}
case "$engine" in
  mysql) repo=mysql; seed=mysql/10-meter.sql ;;
  postgres) repo=postgres; seed=postgres/10-meter.sql ;;
  mongodb) repo=mongo; seed=mongo/10-meter.js ;;
  *) echo "PILOT_ENGINE must be mysql, postgres or mongodb" >&2; exit 2 ;;
esac
dataset=${PILOT_DATASET-canonical}
case "$dataset" in canonical|expanded) ;; *) echo "select canonical or expanded" >&2; exit 2 ;; esac
mkdir -m 700 "$out"
out=$(cd "$out" && pwd)
tmp=$(mktemp -d "$out/.build.XXXXXX")
stage_tag=
cleanup() {
  if [[ -n $stage_tag ]]; then docker image rm "$stage_tag" >/dev/null; fi
  rm -rf "$tmp"
}
trap cleanup EXIT
cd "$tmp"
scripts="$root/services/db-mcp/pilot"
seed_files=("${seed##*/}" "$engine-container.sh" native-counts.sh prepare-dataset.sh)
cp "$root/local/bootstrap/db-mcp/$seed" .
for script in "${seed_files[@]:1}"; do cp "$scripts/$script" .; done
if [[ $dataset == expanded ]]; then
  cp "$scripts/seed-expanded.sh" .
  seed_files+=(seed-expanded.sh)
fi
shasum -a 256 "${seed_files[@]}" >seed-checksums
seed_revision=$(shasum -a 256 seed-checksums | cut -d' ' -f1)
printf '%s %s %s\n' "$engine" "$dataset" "$seed_revision" >pilot-profile
TZ=UTC touch -t 198001020000 pilot-profile
package() {
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go -C "$root/services/db-mcp" build -tags lambda.norpc -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "$tmp/bootstrap" "./cmd/db-mcp-$1"
  chmod 0755 bootstrap
  TZ=UTC touch -t 198001020000 bootstrap
  shift
  TZ=UTC zip -Xq "$zip_path" bootstrap pilot-profile "$@"
}
zip_path="$out/router.zip"
package router
if [[ $mode == hourly ]]; then
  compose_image=$(sed -n "s/^    image: \\($repo:[^ ]*\\)\$/\\1/p" "$root/local/docker-compose.db-mcp.yml")
  [[ $compose_image == "$repo":*@sha256:* ]]
  docker pull --platform linux/amd64 "$compose_image" >/dev/null
  # Classic Docker and containerd can report different IDs for the same
  # image. A tag in the archive survives import on either image store.
  tag="mlp-db-mcp-fixture:$(openssl rand -hex 16)"
  docker image tag "$compose_image" "$tag"
  stage_tag=$tag
  printf '%s\n' "$stage_tag" >image-tag
  docker image save --platform linux/amd64 -o "$engine.tar" "$stage_tag"
  tar -xOf "$engine.tar" manifest.json | jq -e --arg tag "$stage_tag" 'length == 1 and .[0].RepoTags == [$tag]' >/dev/null
  bash "$root/services/db-mcp/pilot/certificates.sh" "$engine"
  ca="$engine-ca.pem"
  chmod 0644 "$ca"
  TZ=UTC touch -t 198001020000 "$ca"
  zip_path="$out/executor.zip"
  package executor "$ca"
  tar -cf "$out/fixture.tar" "$engine.tar" image-tag "$ca" server-cert.pem server-key.pem pilot-profile seed-checksums "${seed_files[@]}"
fi
cd "$out"
if [[ $mode == hourly ]]; then
  shasum -a 256 router.zip executor.zip fixture.tar | tee SHA256SUMS
else
  shasum -a 256 router.zip | tee SHA256SUMS
fi
