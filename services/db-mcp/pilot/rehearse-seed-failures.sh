#!/usr/bin/env bash
# Test the exact archived loader in a disposable local container. No test knobs enter the package.
set -euo pipefail
engine=${1:?engine} name=${2:?container} probe=${3:?probe}
case "$engine" in postgres) port=5432 ;; mysql) port=3306 ;; mongodb) port=27017 ;; *) exit 2 ;; esac
endpoint=$(docker context inspect --format '{{.Endpoints.docker.Host}}')
[[ $endpoint == unix://* && ${DOCKER_HOST:-unix://} == unix://* &&
   $name =~ ^mlp-db-mcp-test-[0-9a-f]{16}$ && $(docker port "$name" "$port/tcp") == 127.0.0.1:* ]]
case "$probe" in interrupt|duplicate) ;; *) exit 2 ;; esac
owner() {
  case "$engine" in
    postgres) docker exec -u postgres "$name" psql -XAtq -v ON_ERROR_STOP=1 -d meter_demo -c "$1" ;;
    mysql) docker exec -u 0 "$name" sh -ec 'export MYSQL_PWD="$(cat /run/mcp-owner)"; exec mysql -NB -uroot meter_demo -e "$1"' sh "$1" ;;
    mongodb) docker exec -u 0 "$name" mongosh --quiet --norc --host 127.0.0.1 --tls --tlsCAFile /run/mcp-ca.pem admin \
      --eval "db.auth('fixture_admin', require('fs').readFileSync('/run/mcp-owner','utf8')); const m=db.getSiblingDB('meter_demo'); $1" ;;
  esac
}
if [[ $probe == interrupt ]]; then
  if [[ $engine == mongodb ]]; then
    # The MongoDB shell interprets the literal comparison operator.
    # shellcheck disable=SC2016
    owner 'if (m.runCommand({collMod:"meter_events",validator:{sequence_no:{$lte:1088}}}).ok !== 1) throw Error("failed to install test rule")' >/dev/null
  else
    owner 'ALTER TABLE meter_events ADD CONSTRAINT mcp_stop_seed CHECK (sequence_no <= 1088)'
  fi
fi
log=$(mktemp)
trap 'rm -f "$log"' EXIT
if bash ./prepare-dataset.sh "$engine" "$name" expanded >"$log" 2>&1; then
  echo "$probe unexpectedly succeeded" >&2; exit 1
fi
if grep -q 'phase=native-verified' "$log"; then echo "incorrect readiness" >&2; exit 1; fi
if [[ $probe == interrupt ]]; then
  grep -Eiq 'check constraint|document failed validation' "$log"
  if [[ $engine == mongodb ]]; then
    [[ $(owner 'print(m.meter_events.countDocuments({state:"scale"}))') == 1024 ]]
    if bash ./prepare-dataset.sh "$engine" "$name" expanded >"$log" 2>&1; then exit 1; fi
    grep -q 'unexpected native counts' "$log"
    owner 'if (m.runCommand({collMod:"meter_events",validator:{}}).ok !== 1) throw Error("failed to remove test rule"); m.meter_events.deleteMany({state:"scale"})' >/dev/null
  else
    [[ $(owner "SELECT COUNT(*) FROM meter_events WHERE state='scale'") == 0 ]]
    owner 'ALTER TABLE meter_events DROP CONSTRAINT mcp_stop_seed'
  fi
else
  grep -q 'unexpected native counts' "$log"
fi
echo "$engine $probe refused readiness; fixture state verified."
