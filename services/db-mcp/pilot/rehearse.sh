#!/usr/bin/env bash
# Run one packaged database fixture on a random loopback port.
set -euo pipefail
umask 077
root=$(cd "$(dirname "$0")/../../.." && pwd)
engine=${PILOT_ENGINE:-mysql}
case "$engine" in
  mysql) port=3306 ;;
  postgres) port=5432 ;;
  mongodb) port=27017 ;;
  *) echo "PILOT_ENGINE must be mysql, postgres or mongodb" >&2; exit 2 ;;
esac
dataset=${PILOT_DATASET-canonical}
case "$dataset" in canonical|expanded) ;; *) echo "select canonical or expanded" >&2; exit 2 ;; esac
failure_checks=${PILOT_SEED_FAILURES-0}
case "$dataset/$failure_checks" in */0|expanded/1) ;; *) echo "seed failure rehearsal requires an expanded candidate" >&2; exit 2 ;; esac
scale=${PILOT_LOCAL_SCALE-0}
case "$scale" in
  0|1) ;;
  *) echo "PILOT_LOCAL_SCALE must be 0 or 1" >&2; exit 2 ;;
esac
if [[ $scale == 1 || $dataset == expanded ]]; then
    endpoint=$(docker context inspect --format '{{.Endpoints.docker.Host}}')
    [[ $endpoint == unix://* && ${DOCKER_HOST:-unix://} == unix://* ]] ||
      { echo "the scale rehearsal requires a local Docker socket" >&2; exit 2; }
fi
work=$(mktemp -d)
work=$(cd "$work" && pwd -P)
name="mlp-db-mcp-test-$(openssl rand -hex 8)"
loaded_tag=
cleanup() {
  local status=$? failed=0 containers volumes matches volume
  trap - EXIT
  cd "$root"
  containers=$(docker container ls -aq --filter "name=^/${name}$") || failed=1
  if [[ -n $containers ]]; then
    volumes=$(docker inspect --format '{{range .Mounts}}{{if eq .Type "volume"}}{{println .Name}}{{end}}{{end}}' "$name") || failed=1
    docker rm -fv "$name" >/dev/null || failed=1
    for volume in $volumes; do
      matches=$(docker volume ls -q --filter "name=^$volume$") || failed=1
      [[ -z $matches ]] || failed=1
    done
  fi
  if [[ -n $loaded_tag ]]; then
    docker image rm "$loaded_tag" >/dev/null || failed=1
  fi
  rm -rf "$work" || failed=1
  containers=$(docker container ls -aq --filter "name=^/${name}$") || failed=1
  if [[ -n $containers || -e $work || $failed != 0 ]]; then
    echo "Local $engine fixture cleanup could not be verified." >&2
    exit 1
  fi
  echo "Verified cleanup of the local $engine container, volumes and temporary files."
  exit "$status"
}
trap cleanup EXIT
if [[ $# == 0 ]]; then
  artifacts="$work/artifacts"
  bash "$root/services/db-mcp/pilot/package.sh" hourly "$artifacts"
else
  artifacts=$(cd "$1" && pwd -P)
fi
(cd "$artifacts" && shasum -a 256 -c SHA256SUMS)
cd "$work"
echo "Rehearsing $engine fixture.tar ($(wc -c < "$artifacts/fixture.tar" | tr -d ' ') bytes)"
tar -xf "$artifacts/fixture.tar"
revision=$(shasum -a 256 seed-checksums | cut -d' ' -f1)
[[ $(cat pilot-profile) == "$engine $dataset $revision" ]]
shasum -a 256 -c seed-checksums
for zip in router executor; do unzip -p "$artifacts/$zip.zip" pilot-profile | cmp - pilot-profile; done
if [[ $dataset == canonical ]]; then [[ ! -e seed-expanded.sh ]]; else [[ -f seed-expanded.sh ]]; fi
ca="$engine-ca.pem"
unzip -p "$artifacts/executor.zip" "$ca" | cmp - "$ca"
openssl verify -CAfile "$ca" server-cert.pem >/dev/null
openssl x509 -in "$ca" -noout -checkend 7200 >/dev/null
openssl x509 -in server-cert.pem -noout -checkend 7200 >/dev/null
image=$(cat image-tag)
[[ $image =~ ^mlp-db-mcp-fixture:[a-f0-9]{32}$ ]]
if ! docker image inspect "$image" >/dev/null 2>&1; then loaded_tag=$image; fi
docker image load --input "$engine.tar" >/dev/null
[[ $(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$image") == linux/amd64 ]]
fixture_args=("$image" "$name" "127.0.0.1::$port" "$work/credentials")
if [[ $engine == postgres ]]; then fixture_args+=(--check-restart); fi
bash "$engine-container.sh" "${fixture_args[@]}"
bash ./prepare-dataset.sh "$engine" "$name" canonical
binding=$(docker port "$name" "$port/tcp")
[[ $binding == 127.0.0.1:* ]]
export PILOT_TEST_PORT=${binding##*:} PILOT_TEST_CA="$work/$ca" PILOT_TEST_READER="$work/credentials/reader"
mkdir -m 700 "$work/unrelated"
(cd "$work/unrelated" && bash "$root/services/db-mcp/pilot/certificates.sh" "$engine")
export PILOT_TEST_OTHER_CA="$work/unrelated/$ca"
PILOT_TEST_DATASET=canonical go -C "$root/services/db-mcp" test -race -tags=integration -count=1 -timeout=2m -v -run '^TestPackagedPilot$' ./internal/pilot

# Launch the actual stdio CLI against a loopback HTTPS endpoint inside this
# disposable Linux container. No host DNS, trust store or AWS profile changes.
mkdir -m 700 verifier
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C "$root/services/db-mcp" build -trimpath -o "$work/verifier/bridge" ./cmd/mlp-db-mcp
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C "$root/services/db-mcp" test -c -tags=integration -o "$work/verifier/pilot.test" ./internal/pilot
host=rehearsal.lambda-url.us-east-1.on.aws
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj "/CN=$host" \
  -addext "subjectAltName=DNS:$host" -keyout verifier/url.key -out verifier/url.crt >/dev/null 2>&1
cp "$ca" verifier/db-ca.pem
cp "$PILOT_TEST_OTHER_CA" verifier/other-ca.pem
dir=/tmp/mcp-local-verifier
wrong_db_host=uncertified-db.invalid
docker exec -u 0 "$name" sh -ec 'mkdir -m 700 "$1"; printf "127.0.0.1 %s %s\n" "$2" "$3" >> /etc/hosts' sh "$dir" "$host" "$wrong_db_host"
docker cp verifier/. "$name:$dir"
check_compiled() {
  docker exec -u 0 -e PILOT_ENGINE="$engine" -e PILOT_TEST_DATASET="$1" -e PILOT_TEST_PORT="$port" \
    -e PILOT_TEST_READER=/run/mcp-reader -e PILOT_TEST_CA="$dir/db-ca.pem" -e PILOT_TEST_OTHER_CA="$dir/other-ca.pem" \
    -e PILOT_TEST_WRONG_HOST="$wrong_db_host" \
    -e PILOT_TEST_BRIDGE="$dir/bridge" -e PILOT_TEST_URL_CERT="$dir/url.crt" -e PILOT_TEST_URL_KEY="$dir/url.key" \
    "$name" "$dir/pilot.test" -test.v -test.run '^TestPackagedPilot$' -test.timeout 2m
}
check_compiled canonical
if [[ $dataset == expanded ]]; then
  if [[ $failure_checks == 1 ]]; then bash "$root/services/db-mcp/pilot/rehearse-seed-failures.sh" "$engine" "$name" interrupt; fi
  TIMEFORMAT="native qualification seconds=%3R"
  time bash ./prepare-dataset.sh "$engine" "$name" expanded
  check_compiled expanded
  bash "$root/services/db-mcp/pilot/rehearse-seed-failures.sh" "$engine" "$name" duplicate
elif [[ $scale == 1 ]]; then
  bash "$root/services/db-mcp/pilot/local-scale.sh" "$engine" "$name"
  check_compiled expanded
fi
