#!/usr/bin/env bash
# Bootstrap the first user from the container's loopback interface, over TLS.
set -euo pipefail
trap 'echo "MongoDB fixture failed at line $LINENO" >&2' ERR
umask 077
image=${1:?image} name=${2:?name} binding=${3:?binding} credentials=${4:?private credential directory}
mkdir -m 700 "$credentials"
for user in root reader; do openssl rand -hex 32 | tr -d '\n' >"$credentials/$user"; done
cat server-cert.pem server-key.pem >mongod.pem
chmod 0400 "$credentials/root" "$credentials/reader" mongod.pem
chmod 0444 mongodb-ca.pem 10-meter.js
docker create --platform linux/amd64 --pull=never --name "$name" -p "$binding" \
  -v "$PWD/10-meter.js:/run/mcp-seed.js:ro" -v "$PWD/mongodb-ca.pem:/run/mcp-ca.pem:ro" \
  "$image" sh -ec '
    chown 0:0 /run/mcp-owner /run/mcp-reader /run/mcp-server.pem
    install -d -m 0700 -o mongodb -g mongodb /run/mcp-mongod
    install -m 0400 -o mongodb -g mongodb /run/mcp-server.pem /run/mcp-mongod/server.pem
    exec docker-entrypoint.sh mongod --bind_ip_all --auth \
      --tlsMode requireTLS --tlsCertificateKeyFile /run/mcp-mongod/server.pem --tlsCAFile /run/mcp-ca.pem \
      --tlsAllowConnectionsWithoutCertificates
  ' >/dev/null
docker cp "$credentials/root" "$name:/run/mcp-owner"
docker cp "$credentials/reader" "$name:/run/mcp-reader"
docker cp mongod.pem "$name:/run/mcp-server.pem"
docker start "$name" >/dev/null
shell() {
  docker exec -u 0 "$name" mongosh --quiet --norc --host 127.0.0.1 --tls --tlsCAFile /run/mcp-ca.pem "$@"
}
for ((i=0; i<90; i++)); do
  if shell admin --eval 'quit(db.runCommand({ping:1}).ok === 1 ? 0 : 1)' >/dev/null 2>&1; then break; fi
  [[ $(docker inspect -f '{{.State.Running}}' "$name") == true ]] || { echo "MongoDB exited during startup" >&2; exit 1; }
  sleep 1
done
docker exec -u 0 "$name" sh -ec '
  for f in /run/mcp-owner /run/mcp-reader /run/mcp-server.pem; do
    test "$(stat -c %u:%g:%a "$f")" = 0:0:400
  done
'
docker exec -u 65534:65534 "$name" sh -ec 'test ! -r /run/mcp-owner && test ! -r /run/mcp-reader &&
  test ! -r /run/mcp-server.pem && test ! -r /run/mcp-mongod/server.pem'
shell admin --eval '
  const password = require("fs").readFileSync("/run/mcp-owner", "utf8");
  db.createUser({user:"fixture_admin", pwd:password, roles:["root"]});
  db.auth("fixture_admin", password);
  process.env.METER_READER = require("fs").readFileSync("/run/mcp-reader", "utf8");
  load("/run/mcp-seed.js");
' >/dev/null
# $set below is a MongoDB update operator.
# shellcheck disable=SC2016
shell meter_demo --eval '
  db.auth("meter_reader", require("fs").readFileSync("/run/mcp-reader","utf8"));
  if (db.readings.countDocuments({state:"ready"}) !== 32) quit(1);
  for (const op of [
    () => db.meter_events.findOne({}),
    () => db.meter_events.updateOne({sequence_no:-1}, {$set:{watts:0}})
  ]) {
    try { op(); quit(1); } catch (e) { if (e.code !== 13) throw e; }
  }
  print("MongoDB " + db.version() + " verified 32 ready readings, TLS and both native grant denials.");
'
