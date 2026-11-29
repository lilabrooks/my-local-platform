#!/usr/bin/env bash
# Starts the same private fixture on EC2 and in the local rehearsal.
set -euo pipefail
trap 'echo "PostgreSQL fixture failed at line $LINENO" >&2' ERR
umask 077
image=${1:?image} name=${2:?name} binding=${3:?binding} credentials=${4:?private credential directory}
mkdir -m 700 "$credentials"
for user in root reader; do openssl rand -hex 32 | tr -d '\n' >"$credentials/$user"; done
cat >pg_hba.conf <<'HBA'
local   all postgres              peer
local   all all                   reject
hostssl all all 0.0.0.0/0          scram-sha-256
hostssl all all ::/0               scram-sha-256
HBA
# The image runs this child only when initializing an empty database.
cat >10-meter.sh <<'INIT'
#!/bin/sh
set -eu
METER_READER=$(cat /run/mcp-postgres/seed-reader)
rm /run/mcp-postgres/seed-reader
export METER_READER
exec psql -X --no-password -v ON_ERROR_STOP=1 -h /var/run/postgresql \
  --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" -f /run/mcp-seed.sql
INIT
# Copy private files before startup so Linux ownership is enforced on every host.
chmod 0400 "$credentials/root" "$credentials/reader" server-key.pem
chmod 0444 postgres-ca.pem server-cert.pem 10-meter.sql pg_hba.conf
chmod 0555 10-meter.sh
docker create --platform linux/amd64 --pull=never --name "$name" -p "$binding" \
  -e POSTGRES_DB=meter_demo -e POSTGRES_PASSWORD_FILE=/run/mcp-postgres/owner \
  -v "$PWD/10-meter.sql:/run/mcp-seed.sql:ro" \
  -v "$PWD/postgres-ca.pem:/run/mcp-ca.pem:ro" -v "$PWD/server-cert.pem:/run/mcp-cert.pem:ro" \
  -v "$PWD/pg_hba.conf:/run/mcp-hba.conf:ro" \
  "$image" sh -ec '
    chown 0:0 /run/mcp-owner /run/mcp-reader /run/mcp-key.pem
    install -d -m 0700 -o postgres -g postgres /run/mcp-postgres
    install -m 0600 -o postgres -g postgres /run/mcp-key.pem /run/mcp-postgres/server.key
    install -m 0400 -o postgres -g postgres /run/mcp-owner /run/mcp-postgres/owner
    if [ ! -s "$PGDATA/PG_VERSION" ]; then
      install -m 0400 -o postgres -g postgres /run/mcp-reader /run/mcp-postgres/seed-reader
    fi
    exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/run/mcp-cert.pem \
      -c ssl_key_file=/run/mcp-postgres/server.key -c hba_file=/run/mcp-hba.conf
  ' >/dev/null
docker cp "$credentials/root" "$name:/run/mcp-owner"
docker cp "$credentials/reader" "$name:/run/mcp-reader"
docker cp server-key.pem "$name:/run/mcp-key.pem"
docker cp 10-meter.sh "$name:/docker-entrypoint-initdb.d/10-meter.sh"
docker start "$name" >/dev/null
query() {
  docker exec "$name" sh -ec 'export PGPASSWORD="$(cat /run/mcp-reader)" PGSSLMODE=verify-full PGSSLROOTCERT=/run/mcp-ca.pem
    exec psql -XAtq -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -h 127.0.0.1 -U meter_reader -d meter_demo -c "$1"' sh "$1"
}
verify_reader_and_postmaster() {
  local i value
  for ((i=0; i<90; i++)); do
    if value=$(query "SELECT count(*) FROM readings WHERE state='ready'" 2>/dev/null) && [[ $value == 32 ]]; then break; fi
    [[ $(docker inspect -f '{{.State.Running}}' "$name") == true ]] || { echo "PostgreSQL exited during startup" >&2; exit 1; }
    sleep 1
  done
  [[ $(query "SELECT count(*) FROM readings WHERE state='ready'") == 32 ]]
  [[ $(query 'SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()') == t ]]
  docker exec -u postgres "$name" sh -ec '
    set -o pipefail
    read -r pid < "$PGDATA/postmaster.pid"
    test ! -e /run/mcp-postgres/seed-reader
    names=$(tr "\000" "\n" < "/proc/$pid/environ" | cut -d= -f1)
    printf "%s\n" "$names" | grep -Fx PGDATA >/dev/null
    if printf "%s\n" "$names" | grep -Fx METER_READER >/dev/null; then
      echo "reader credential variable reached the running postmaster" >&2; exit 1
    fi
  '
}
verify_reader_and_postmaster
if [[ ${5:-} == --check-restart ]]; then
  docker restart "$name" >/dev/null
  verify_reader_and_postmaster
  echo "PostgreSQL counted 32 after restart and both postmasters omitted METER_READER."
fi
if denial=$(docker exec -u 65534:65534 "$name" psql -XAtq -U postgres -d meter_demo -c 'SELECT 1' 2>&1) ||
  [[ $denial != *'Peer authentication failed'* ]]; then
  echo "Expected PostgreSQL peer authentication to reject an unrelated OS user" >&2; exit 1
fi
docker exec -u 0 "$name" sh -ec '
  for f in /run/mcp-owner /run/mcp-reader /run/mcp-key.pem; do
    test "$(stat -c %u:%g:%a "$f")" = 0:0:400
  done
'
docker exec -u 65534:65534 "$name" sh -ec 'test ! -r /run/mcp-owner && test ! -r /run/mcp-reader &&
  test ! -r /run/mcp-key.pem && test ! -r /run/mcp-postgres/server.key'
for stmt in 'SELECT service_note FROM meter_events LIMIT 1' 'UPDATE readings SET watts=0 WHERE false'; do
  if denial=$(query "$stmt" 2>&1) || [[ $denial != *'42501:'* ]]; then
    echo "Expected PostgreSQL insufficient_privilege for the excluded operation" >&2; exit 1
  fi
done
echo "PostgreSQL $(query 'SHOW server_version') verified 32 ready readings, TLS and both native grant denials."
