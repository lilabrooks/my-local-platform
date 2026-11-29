#!/usr/bin/env bash
# Run only inside the private fixture bootstrap or the guarded local rehearsal.
set -euo pipefail
engine=${1:?engine} name=${2:?container}
case "$engine" in postgres) port=5432 ;; mysql) port=3306 ;; mongodb) port=27017 ;; *) exit 2 ;; esac
endpoint=$(docker context inspect --format '{{.Endpoints.docker.Host}}')
[[ $endpoint == unix://* && ${DOCKER_HOST:-unix://} == unix://* ]] || exit 2
if [[ $name == "mlp-db-mcp-$engine" ]]; then
  [[ $(docker port "$name" "$port/tcp") == "10.73.0.10:$port" ]] || exit 2
else
  [[ $name =~ ^mlp-db-mcp-test-[0-9a-f]{16}$ && $(docker port "$name" "$port/tcp") == 127.0.0.1:* ]] || exit 2
fi
case "$engine" in
  postgres)
    docker exec -i -u postgres "$name" psql -Xq -v ON_ERROR_STOP=1 -d meter_demo <<'SQL'
BEGIN;
CREATE UNIQUE INDEX meter_local_sequence ON meter_events(sequence_no);
INSERT INTO meter_events (sequence_no, station, state, watts, service_note)
SELECT i+64, 'scale-' || lpad((i%16)::text,2,'0'), 'scale', (i%1000)*10, 'synthetic scale reading'
FROM generate_series(1,131072) AS i;
COMMIT;
SQL
    ;;
  mysql)
    # sequence_no is already the primary key in the packaged MySQL fixture.
    docker exec -i -u 0 "$name" sh -ec 'export MYSQL_PWD="$(cat /run/mcp-owner)"
      exec mysql --protocol=SOCKET -uroot meter_demo' <<'SQL'
INSERT INTO meter_events (sequence_no, station, state, watts, service_note)
WITH RECURSIVE digits(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM digits WHERE n<511),
ids AS (SELECT hi.n*512+lo.n+1 AS i FROM digits hi CROSS JOIN digits lo WHERE hi.n<256)
SELECT i+64, CONCAT('scale-', LPAD(MOD(i,16),2,'0')), 'scale', MOD(i,1000)*10, 'synthetic scale reading' FROM ids;
SQL
    ;;
  mongodb)
    shell() { docker exec -u 0 "$name" mongosh --quiet --norc --host 127.0.0.1 --tls --tlsCAFile /run/mcp-ca.pem "$@"; }
    shell admin --eval '
      db.auth("fixture_admin", require("fs").readFileSync("/run/mcp-owner", "utf8"));
      const events = db.getSiblingDB("meter_demo").meter_events;
      events.createIndex({sequence_no:1}, {unique:true});
      for (let first=1; first<=131072; first+=1024) {
        const batch = Array.from({length:1024}, (_, offset) => {
          const i = first + offset;
          return {sequence_no:NumberInt(i+64), station:"scale-"+String(i%16).padStart(2,"0"),
                  state:"scale", watts:NumberInt((i%1000)*10), service_note:"synthetic scale reading"};
        });
        events.insertMany(batch);
      }
    ' >/dev/null
    ;;
  *) exit 2 ;;
esac
