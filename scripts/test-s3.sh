#!/usr/bin/env bash
# The common store tests on a real S3 server, SeaweedFS in Docker: one bucket
# without versioning and one with it.
set -euo pipefail
cd "$(dirname "$0")/.."

id=$(docker run -d --rm -p 127.0.0.1::8333 "${PIPER_S3_E2E_IMAGE:-chrislusf/seaweedfs:4.60}" server -s3 -dir=/data -ip.bind=0.0.0.0)
trap 'docker rm -f "$id" >/dev/null' EXIT
server="http://$(docker port "$id" 8333/tcp | head -1)"

put() { curl -fsS -o /dev/null -X PUT "$@"; }
for bucket in off on; do
  curl -fsS -o /dev/null --retry 60 --retry-delay 1 --retry-all-errors -X PUT "$server/store-$bucket"
done
put -d '<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Enabled</Status></VersioningConfiguration>' "$server/store-on?versioning"

for versioning in Off On; do
  bucket="store-$(echo "$versioning" | tr '[:upper:]' '[:lower:]')"
  PIPER_S3_E2E_VERSIONING=$versioning \
  PIPER_S3_E2E_URL="s3://$bucket?region=us-east-1&s3ForcePathStyle=true&accessKey=any&secretKey=any&endpoint=$server" \
    go test ./internal/storage -run '^TestS3Store$' -count=1 -v -timeout=3m
done
