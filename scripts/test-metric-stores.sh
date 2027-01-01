#!/usr/bin/env bash
# The common test of metric stores on real servers in Docker, for every store
# that stats.metrics.url supports or for those named: in what Piper makes, and in
# what docs/guide/metric-stores.md tells to make. Ends with one line for each.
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

# own runs the contract in the store the guide tells to make.
own() { PIPER_TEST_METRICS_AUTO_CREATE=false contract; }

# block LANGUAGE prints the first block of that language in the guide.
block() { sed -n "/^\`\`\`$1\$/,/^\`\`\`\$/p" docs/guide/metric-stores.md | sed '/^```/d' | sed 's/piper\([.-]\)/own\1/g'; }

elastic_api() {
  PIPER_TEST_METRICS_URL="elasticsearch://$host/piper" contract &&
    block json | curl -fsS -o /dev/null -X PUT "http://$host/own-metrics-000001" -H 'Content-Type: application/json' --data-binary @- &&
    PIPER_TEST_METRICS_URL="elasticsearch://$host/own" own
}

check() {
  case $1 in
  clickhouse)
    start "${PIPER_CLICKHOUSE_IMAGE:-clickhouse/clickhouse-server:25.8}" 8123 /ping -e CLICKHOUSE_USER=piper -e CLICKHOUSE_PASSWORD=$password &&
      export PIPER_TEST_METRICS_USERNAME=piper PIPER_TEST_METRICS_PASSWORD=$password &&
      PIPER_TEST_METRICS_URL="clickhouse://$host/piper" contract &&
      curl -fsS "http://piper:$password@$host/" --data-binary 'CREATE DATABASE own' &&
      block sql | curl -fsS "http://piper:$password@$host/" --data-binary @- &&
      PIPER_TEST_METRICS_URL="clickhouse://$host/own" own
    ;;
  elasticsearch)
    start "${PIPER_ELASTICSEARCH_IMAGE:-docker.elastic.co/elasticsearch/elasticsearch:8.15.0}" 9200 /_cluster/health \
      -e discovery.type=single-node -e xpack.security.enabled=false -e ES_JAVA_OPTS="-Xms512m -Xmx512m" && elastic_api
    ;;
  opensearch)
    start "${PIPER_OPENSEARCH_IMAGE:-opensearchproject/opensearch:2.19.1}" 9200 /_cluster/health \
      -e discovery.type=single-node -e DISABLE_SECURITY_PLUGIN=true -e DISABLE_INSTALL_DEMO_CONFIG=true -e OPENSEARCH_JAVA_OPTS="-Xms512m -Xmx512m" && elastic_api
    ;;
  influxdb)
    start "${PIPER_INFLUXDB_IMAGE:-influxdb:2.7}" 8086 /health -e DOCKER_INFLUXDB_INIT_MODE=setup -e DOCKER_INFLUXDB_INIT_USERNAME=piper \
      -e DOCKER_INFLUXDB_INIT_PASSWORD=$password -e DOCKER_INFLUXDB_INIT_ADMIN_TOKEN=$password -e DOCKER_INFLUXDB_INIT_ORG=piper -e DOCKER_INFLUXDB_INIT_BUCKET=piper || return 1
    for _ in $(seq 30); do # the setup runs on a server of its own first
      curl -fsS -H "Authorization: Token $password" "http://$host/api/v2/buckets?name=piper" >/dev/null 2>&1 && break
      sleep 1
    done
    PIPER_TEST_METRICS_TOKEN=$password PIPER_TEST_METRICS_URL="influxdb://$host/piper?org=piper" contract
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
