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

# Only the selected fixture owner seeds the data. Native checks open a fresh reader session.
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
    reader() {
      docker exec -u 0 "$name" sh -ec 'export PGPASSWORD="$(cat /run/mcp-reader)" PGSSLMODE=verify-full PGSSLROOTCERT=/run/mcp-ca.pem
        exec psql -XAtq -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -h 127.0.0.1 -U meter_reader -d meter_demo -c "$1"' sh "$1"
    }
    privileges='42501:'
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
    reader() {
      docker exec -u 0 "$name" sh -ec 'export MYSQL_PWD="$(cat /run/mcp-reader)"
        exec mysql -NB --protocol=TCP -h127.0.0.1 -umeter_reader --ssl-mode=VERIFY_IDENTITY --ssl-ca=/run/mysql-ca.pem meter_demo -e "$1"' sh "$1"
    }
    privileges='ERROR (1142|1143) '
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
    # The update operator is interpreted by mongosh.
    # shellcheck disable=SC2016
    shell meter_demo --eval '
      db.auth("meter_reader", require("fs").readFileSync("/run/mcp-reader", "utf8"));
      for (const [filter, expected] of [[{},131136],[{state:"ready"},32],[{state:"scale"},131072],
                                       [{station:"scale-07"},8192],[{sequence_no:81},1]]) {
        if (db.readings.countDocuments(filter) !== expected) throw Error("unexpected native count");
      }
      for (const excluded of [() => db.meter_events.findOne({}),
             () => db.meter_events.updateOne({sequence_no:-1}, {$set:{watts:0}})]) {
        try { excluded(); } catch (e) { if (e.code === 13) continue; throw e; }
        throw Error("expected a native grant denial");
      }
    ' >/dev/null
    ;;
esac
if [[ $engine != mongodb ]]; then
  counts=$(reader "SELECT COUNT(*), COUNT(CASE WHEN state='ready' THEN 1 END),
    COUNT(CASE WHEN state='scale' THEN 1 END), COUNT(CASE WHEN station='scale-07' THEN 1 END),
    COUNT(CASE WHEN sequence_no=81 THEN 1 END) FROM readings")
  # Native psql defaults to a pipe delimiter; mysql batch mode uses tabs.
  [[ ${counts//$'\t'/|} == '131136|32|131072|8192|1' ]] || { echo "unexpected native counts" >&2; exit 1; }
  for stmt in 'SELECT service_note FROM meter_events LIMIT 1' 'UPDATE readings SET watts=0 WHERE 1=0'; do
    if denial=$(reader "$stmt" 2>&1) || [[ ! $denial =~ $privileges ]]; then
      echo "expected a native grant denial" >&2; exit 1
    fi
  done
fi
echo "$engine native reader verified 131136 total, 32 ready, 131072 scale, 8192 in scale-07, 1 for sequence 81, and both native grant denials."
