#!/usr/bin/env bash
# Both the local TLS rehearsal and the private EC2 fixture run this script.
# The caller supplies the reviewed image ID, container name and port binding.
set -euo pipefail
trap 'echo "MySQL fixture failed at line $LINENO" >&2' ERR
umask 077
image=${1:?image}
name=${2:?name}
binding=${3:?binding}
files=$PWD
secret_dir=${4:?private credential directory}
mkdir -m 700 "$secret_dir"
openssl rand -hex 32 | tr -d '\n' >"$secret_dir/root"
openssl rand -hex 32 | tr -d '\n' >"$secret_dir/reader"
# Copy secrets into the stopped container to establish Linux ownership on
# both Docker Desktop and EC2. The entrypoint reads the passwords as root.
chmod 0400 "$secret_dir/root" "$secret_dir/reader" server-key.pem
chmod 0444 server-cert.pem mysql-ca.pem 10-meter.sql
docker create --platform linux/amd64 --pull=never --name "$name" -p "$binding" \
  -e MYSQL_DATABASE=meter_demo -e MYSQL_USER=meter_reader \
  -e MYSQL_PASSWORD_FILE=/run/mcp-reader -e MYSQL_ROOT_PASSWORD_FILE=/run/mcp-owner \
  -v "$files/10-meter.sql:/docker-entrypoint-initdb.d/10-meter.sql:ro" \
  -v "$files/mysql-ca.pem:/run/mysql-ca.pem:ro" -v "$files/server-cert.pem:/run/mysql-cert.pem:ro" \
  "$image" sh -ec '
    chown 0:0 /run/mcp-owner /run/mcp-reader /run/mcp-key.pem
    install -d -o mysql -g mysql -m 0700 /run/mcp-mysql
    install -o mysql -g mysql -m 0400 /run/mcp-key.pem /run/mcp-mysql/server.key
    exec docker-entrypoint.sh mysqld --require-secure-transport=ON \
      --ssl-ca=/run/mysql-ca.pem --ssl-cert=/run/mysql-cert.pem --ssl-key=/run/mcp-mysql/server.key
  ' >/dev/null
docker cp "$secret_dir/root" "$name:/run/mcp-owner"
docker cp "$secret_dir/reader" "$name:/run/mcp-reader"
docker cp server-key.pem "$name:/run/mcp-key.pem"
docker start "$name" >/dev/null
query() {
  docker exec "$name" sh -ec 'export MYSQL_PWD="$(cat /run/mcp-reader)"; exec mysql -NB --protocol=TCP -h127.0.0.1 -umeter_reader --ssl-mode=VERIFY_IDENTITY --ssl-ca=/run/mysql-ca.pem meter_demo -e "$1"' sh "$1"
}
for ((i=0; i<90; i++)); do
  if value=$(query "SELECT COUNT(*) FROM readings WHERE state='ready'" 2>/dev/null) && [[ $value == 32 ]]; then break; fi
  [[ $(docker inspect -f '{{.State.Running}}' "$name") == true ]] || { echo "MySQL exited during startup" >&2; exit 1; }
  sleep 1
done
[[ $(query "SELECT COUNT(*) FROM readings WHERE state='ready'") == 32 ]]
[[ $(query "SHOW SESSION STATUS LIKE 'Ssl_cipher'") == *$'\t'?* ]]
docker exec -u 0 "$name" sh -ec '
  for f in /run/mcp-owner /run/mcp-reader /run/mcp-key.pem; do
    test "$(stat -c %u:%g:%a "$f")" = 0:0:400
  done
  test "$(stat -c %U:%G:%a /run/mcp-mysql/server.key)" = mysql:mysql:400
'
docker exec -u 65534:65534 "$name" sh -ec '
  for f in /run/mcp-owner /run/mcp-reader /run/mcp-key.pem /run/mcp-mysql/server.key; do
    test ! -r "$f"
  done
'
echo "MySQL UID 65534 could not read either password or either copy of the TLS private key."
for stmt in 'SELECT service_note FROM meter_events LIMIT 1' 'UPDATE readings SET watts=0 WHERE 1=0'; do
  if denial=$(query "$stmt" 2>&1) || [[ $denial != *'ERROR 1142 '* && $denial != *'ERROR 1143 '* ]]; then
    echo "Native MySQL grant did not deny the excluded operation as expected." >&2
    exit 1
  fi
done
echo "MySQL $(query 'SELECT VERSION()') verified 32 ready readings, TLS and both native grant denials."
