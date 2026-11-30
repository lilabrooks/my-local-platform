#!/usr/bin/env bash
# Opt-in local MongoDB replica-read experiment. Run from any working directory.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)
REPLICA_IMAGE=$(sed -nE 's/^    image: (mongo:[^ ]+@sha256:[a-f0-9]{64})$/\1/p' "$root/local/docker-compose.db-mcp.yml")
[[ "$REPLICA_IMAGE" =~ ^mongo:[^[:space:]]+@sha256:[a-f0-9]{64}$ ]]
export REPLICA_IMAGE
project="mlp-replica-$(openssl rand -hex 8)"
scratch=$(mktemp -d)
export REPLICA_PRIVATE="$scratch/private"
compose=(docker compose --project-name "$project" -f "$here/compose.yml")

cleanup() {
  local rc=$? filter="label=com.docker.compose.project=$project" inventory clean=true
  trap - EXIT
  # A second interrupt would otherwise end teardown before the inventory check.
  trap '' INT TERM
  set +e
  "${compose[@]}" down --volumes --remove-orphans || clean=false
  for list in 'container ls -aq' 'network ls -q' 'volume ls -q'; do
    # These fixed words select a Docker inventory; the filter is a separate argument.
    # shellcheck disable=SC2086
    inventory=$(docker $list --filter "$filter") || clean=false
    if [[ -n "$inventory" ]]; then echo "Fixture resources remain: $list ($project)" >&2; clean=false; fi
  done
  rm -rf -- "$scratch" || clean=false
  if [[ "$clean" == true ]]; then
    echo 'Replica fixture removed: zero project containers, networks and volumes.'
  else
    echo "Cleanup incomplete for $project" >&2
    rc=1
  fi
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
mkdir "$REPLICA_PRIVATE"
cd "$REPLICA_PRIVATE"
openssl rand -base64 48 >keyfile
openssl rand -hex 32 >owner
openssl rand -hex 32 >reader
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=Local replica fixture CA' \
  -keyout ca.key -out ca.pem >/dev/null 2>&1
openssl req -new -newkey rsa:2048 -nodes -subj '/CN=localhost' \
  -keyout server.key -out server.csr >/dev/null 2>&1
cat >server.ext <<'EOF'
basicConstraints=critical,CA:FALSE
keyUsage=digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth,clientAuth
subjectAltName=DNS:localhost,IP:127.0.0.1
EOF
openssl x509 -req -in server.csr -CA ca.pem -CAkey ca.key -CAcreateserial -days 1 \
  -extfile server.ext -out server.crt >/dev/null 2>&1
cat server.crt server.key >server.pem
rm -- ca.key ca.srl server.key server.crt server.csr server.ext
cat >catalog.toml <<'EOF'
[[targets]]
name = "replica-mongo"
engine = "mongodb"
environment = "local"
host = "localhost"
port = 59195
database = "meter_demo"
username = "meter_reader"
password_file = "reader"
tls = "verify"
ca_file = "ca.pem"
replica_set = "freshness"
read_preference = "secondary"
[targets.objects]
readings = ["station"]
EOF
cd "$root/services/db-mcp"
GOWORK=off CGO_ENABLED=0 go build -trimpath -o "$scratch/mlp-db-mcp" ./cmd/mlp-db-mcp
"${compose[@]}" up -d
# Members enforce keyfile authentication. Bootstrap the first owner via the
# localhost exception inside the primary container.
shell=(mongosh --quiet --norc --tls --tlsCAFile /fixture/ca.pem)
for port in 59195 59196; do
  ready=false
  for ((i=0; i<40; i++)); do
    if "${compose[@]}" exec -T primary "${shell[@]}" "mongodb://localhost:$port/admin?directConnection=true" \
      --eval 'quit(db.runCommand({ping:1}).ok === 1 ? 0 : 1)' >/dev/null 2>&1; then
      ready=true
      break
    fi
    sleep 1
  done
  [[ "$ready" == true ]] || { echo "Replica member $port did not answer TLS ping" >&2; exit 1; }
done
"${compose[@]}" exec -T primary "${shell[@]}" 'mongodb://localhost:59195/admin?directConnection=true' --file /replica/bootstrap.js
DB_MCP_REPLICA_RUN="$scratch" GOWORK=off go test -tags=replica -count=1 -v \
  -run '^TestMongoReplicaFreshness$' -timeout=2m ./internal/dbmcp | tee "$scratch/probe.log"
# go test also exits zero when a filter matches no tests.
grep -q '^--- PASS: TestMongoReplicaFreshness (' "$scratch/probe.log"
