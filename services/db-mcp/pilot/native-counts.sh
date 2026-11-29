#!/usr/bin/env bash
# A fresh view-only connection verifies native counts and grant denials.
set -euo pipefail
engine=${1:?engine} name=${2:?container} dataset=${3:?dataset}
case "$dataset" in
  canonical) expected='64|32|0|0|0' ;;
  expanded) expected='131136|32|131072|8192|1' ;;
  *) exit 2 ;;
esac
case "$engine" in
  postgres)
    reader() {
      docker exec -u 0 "$name" sh -ec 'export PGPASSWORD="$(cat /run/mcp-reader)" PGSSLMODE=verify-full PGSSLROOTCERT=/run/mcp-ca.pem
        exec psql -XAtq -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -h 127.0.0.1 -U meter_reader -d meter_demo -c "$1"' sh "$1"
    }
    privileges='42501:'
    ;;
  mysql)
    reader() {
      docker exec -u 0 "$name" sh -ec 'export MYSQL_PWD="$(cat /run/mcp-reader)"
        exec mysql -NB --protocol=TCP -h127.0.0.1 -umeter_reader --ssl-mode=VERIFY_IDENTITY --ssl-ca=/run/mysql-ca.pem meter_demo -e "$1"' sh "$1"
    }
    privileges='ERROR (1142|1143) '
    ;;
  mongodb)
    # shellcheck disable=SC2016
    docker exec -u 0 -e MCP_EXPECTED="$expected" "$name" mongosh --quiet --norc --host 127.0.0.1 \
      --tls --tlsCAFile /run/mcp-ca.pem meter_demo --eval '
      db.auth("meter_reader", require("fs").readFileSync("/run/mcp-reader", "utf8"));
      const filters = [{},{state:"ready"},{state:"scale"},{station:"scale-07"},{sequence_no:81}];
      if (filters.map(f => db.readings.countDocuments(f)).join("|") !== process.env.MCP_EXPECTED)
        throw Error("unexpected native counts");
      for (const excluded of [() => db.meter_events.findOne({}),
             () => db.meter_events.updateOne({sequence_no:-1}, {$set:{watts:0}})]) {
        try { excluded(); } catch (e) { if (e.code === 13) continue; throw e; }
        throw Error("expected a native grant denial");
      }
    ' >/dev/null
    ;;
  *) exit 2 ;;
esac
if [[ $engine != mongodb ]]; then
  counts=$(reader "SELECT COUNT(*), COUNT(CASE WHEN state='ready' THEN 1 END),
    COUNT(CASE WHEN state='scale' THEN 1 END), COUNT(CASE WHEN station='scale-07' THEN 1 END),
    COUNT(CASE WHEN sequence_no=81 THEN 1 END) FROM readings")
  # Native psql defaults to a pipe delimiter; mysql batch mode uses tabs.
  [[ ${counts//$'\t'/|} == "$expected" ]] || { echo "unexpected native counts for $dataset" >&2; exit 1; }
  for stmt in 'SELECT service_note FROM meter_events LIMIT 1' 'UPDATE readings SET watts=0 WHERE 1=0'; do
    if denial=$(reader "$stmt" 2>&1) || [[ ! $denial =~ $privileges ]]; then
      echo "expected a native grant denial" >&2; exit 1
    fi
  done
fi
echo "$engine $dataset native counts (total|ready|added|scale-07|sequence 81): $expected; both native grant denials verified."
