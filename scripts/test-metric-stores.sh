#!/usr/bin/env bash
# The common test of metric stores on real servers in Docker, for every store
# that stats.metrics.url supports or for those named. Ends with one line for each.
set -uo pipefail
cd "$(dirname "$0")/.."

password=piper-test
id=""
trap '[ -z "$id" ] || docker rm -fv "$id" >/dev/null' EXIT

# start IMAGE PORT PATH [docker options...] sets id and host, and waits until PATH answers.
start() {
  local image=$1 port=$2 path=$3
  shift 3
  id=$(docker run -d -p "127.0.0.1::$port" "$@" "$image") || return 1
  host=$(docker port "$id" "$port/tcp" | head -1)
  curl -fsS -o /dev/null --retry 90 --retry-delay 1 --retry-all-errors "http://$host$path" 2>/dev/null
}

contract() {
  go test ./internal/statsstore -run '^TestExternalStoreContract$' -count=1 -v -timeout=3m
}

check() {
  case $1 in
  clickhouse)
    start "${PIPER_CLICKHOUSE_IMAGE:-clickhouse/clickhouse-server:25.8}" 8123 /ping -e CLICKHOUSE_USER=piper -e CLICKHOUSE_PASSWORD=$password &&
      PIPER_TEST_METRICS_USERNAME=piper PIPER_TEST_METRICS_PASSWORD=$password \
        PIPER_TEST_METRICS_URL="clickhouse://$host/plain" PIPER_TEST_METRICS_RETENTION_URL="clickhouse://$host/retention" contract
    ;;
  elasticsearch)
    start "${PIPER_ELASTICSEARCH_IMAGE:-docker.elastic.co/elasticsearch/elasticsearch:8.15.0}" 9200 /_cluster/health \
      -e discovery.type=single-node -e xpack.security.enabled=false -e ES_JAVA_OPTS="-Xms512m -Xmx512m" &&
      PIPER_TEST_METRICS_URL="elasticsearch://$host/plain" PIPER_TEST_METRICS_RETENTION_URL="elasticsearch://$host/retention" contract
    ;;
  opensearch)
    start "${PIPER_OPENSEARCH_IMAGE:-opensearchproject/opensearch:2.19.1}" 9200 /_cluster/health \
      -e discovery.type=single-node -e DISABLE_SECURITY_PLUGIN=true -e DISABLE_INSTALL_DEMO_CONFIG=true -e OPENSEARCH_JAVA_OPTS="-Xms512m -Xmx512m" &&
      PIPER_TEST_METRICS_URL="elasticsearch://$host/plain" PIPER_TEST_METRICS_RETENTION_URL="elasticsearch://$host/retention" contract
    ;;
  influxdb)
    start "${PIPER_INFLUXDB_IMAGE:-influxdb:2.7}" 8086 /health -e DOCKER_INFLUXDB_INIT_MODE=setup -e DOCKER_INFLUXDB_INIT_USERNAME=piper \
      -e DOCKER_INFLUXDB_INIT_PASSWORD=$password -e DOCKER_INFLUXDB_INIT_ADMIN_TOKEN=$password -e DOCKER_INFLUXDB_INIT_ORG=piper -e DOCKER_INFLUXDB_INIT_BUCKET=plain || return 1
    local org=""
    for _ in $(seq 30); do # the setup runs on a server of its own first
      org=$(curl -fsS -H "Authorization: Token $password" "http://$host/api/v2/orgs?org=piper" 2>/dev/null | sed -n 's/.*"id": *"\([0-9a-f]*\)".*/\1/p' | head -1)
      [ -n "$org" ] && break
      sleep 1
    done
    PIPER_TEST_METRICS_TOKEN=$password \
      PIPER_TEST_METRICS_URL="influxdb://$host/plain?org=piper" PIPER_TEST_METRICS_RETENTION_URL="influxdb://$host/retention?org=piper&org_id=$org" contract
    ;;
  *)
    echo "unknown store $1" >&2
    return 1
    ;;
  esac
}

[ $# -gt 0 ] || set -- clickhouse elasticsearch opensearch influxdb
failed=0
results=""
for store in "$@"; do
  echo "=== $store"
  if check "$store"; then result=passed; else result=FAILED failed=1; fi
  results+=$(printf '%-14s %s' "$store" "$result")$'\n'
  [ -z "$id" ] || docker rm -fv "$id" >/dev/null
  id=""
done
printf '\n%s' "$results"
exit $failed
