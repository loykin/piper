#!/usr/bin/env bash
# Package direction (docs/architecture/overview.md P6,
# docs/playbooks/backend/package-layout.md): the root package is the only
# public API and server logic lives in internal/. A top-level pkg/ directory
# would look public while depending on internal/, so it must not exist.
set -euo pipefail
cd "$(dirname "$0")/.."

if [ -e pkg ]; then
  echo "pkg/ must not exist: put server code under internal/ and public names in the root package (P6); see docs/playbooks/backend/package-layout.md" >&2
  exit 1
fi
echo "package direction check: OK"
