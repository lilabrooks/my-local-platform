#!/usr/bin/env bash
# Publish eligibility only after both reader checks succeed. The caller owns publication.
set -euo pipefail
engine=${1:?engine} name=${2:?container} dataset=${3:?dataset}
case "$dataset" in canonical|expanded) ;; *) exit 2 ;; esac
stamp() { printf '%s engine=%s dataset=%s phase=%s\n' "$(date -u +%FT%TZ)" "$engine" "$dataset" "$1"; }
stamp native-canonical
bash ./native-counts.sh "$engine" "$name" canonical
if [[ $dataset == expanded ]]; then
  case "$engine" in postgres) data=/var/lib/postgresql ;; mysql) data=/var/lib/mysql ;; mongodb) data=/data/db ;; *) exit 2 ;; esac
  samples=$(mktemp)
  # df includes journal, temporary files and other allocations on this filesystem.
  disk() { docker exec -u 0 "$name" df -Pk "$data" | awk 'NR==2 {print $3}'; }
  disk >"$samples"
  while disk >>"$samples"; do sleep 1; done &
  sampler=$!
  stop_sampling() { kill "$sampler" 2>/dev/null || :; wait "$sampler" 2>/dev/null || :; }
  trap 'stop_sampling; rm -f "$samples"' EXIT
  stamp owner-load-start
  TIMEFORMAT="owner load seconds=%3R"
  time bash ./seed-expanded.sh "$engine" "$name"
  stamp owner-load-end
  stop_sampling
  disk >>"$samples"
  awk 'NR==1 {base=$1} $1>peak {peak=$1} END {printf "filesystem used KiB: initial=%d sampled_peak=%d final=%d interval_s=1\n",base,peak,$1}' "$samples"
  docker exec -u 0 "$name" du -sk "$data"
  rm -f "$samples"
  trap - EXIT
  bash ./native-counts.sh "$engine" "$name" expanded
  echo "Engine-reported base data and index allocation in bytes:"
  case "$engine" in
    postgres) docker exec -u postgres "$name" psql -XAtq -d meter_demo -c "SELECT pg_table_size('meter_events'), pg_indexes_size('meter_events')" ;;
    mysql) docker exec -u 0 "$name" sh -ec 'export MYSQL_PWD="$(cat /run/mcp-owner)"; exec mysql -NB -uroot -e "$1"' sh \
      "SELECT DATA_LENGTH,INDEX_LENGTH FROM information_schema.TABLES WHERE TABLE_SCHEMA='meter_demo' AND TABLE_NAME='meter_events'" ;;
    mongodb) docker exec -u 0 "$name" mongosh --quiet --norc --host 127.0.0.1 --tls --tlsCAFile /run/mcp-ca.pem admin --eval \
      'db.auth("fixture_admin",require("fs").readFileSync("/run/mcp-owner","utf8")); const s=db.getSiblingDB("meter_demo").runCommand({collStats:"meter_events"}); if (s.ok !== 1) throw Error("collStats failed"); print(s.storageSize+"|"+s.totalIndexSize)' ;;
  esac
fi
stamp native-verified
