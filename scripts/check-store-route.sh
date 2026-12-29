#!/usr/bin/env bash
# Fails when Go code outside internal/access names the workload store route:
# a string literal starting with "/store". internal/access owns the route, the
# URL workloads get (WorkloadURL + "/store") and its authorization
# (docs/design/project-isolation.md §6); everything else goes through
# access (StoreSteps, FetchFolders, Tokens.RegisterStore, IsStoreRoute).
#
# Checked in non-test .go files (tracked and untracked). Comment lines are
# ignored. _test.go files and docs are not checked. No allowlist.
set -euo pipefail
cd "$(dirname "$0")/.."

hits=$(
  git grep --untracked -nE '"/store' -- '*.go' ':!*_test.go' ':!internal/access/' \
    | grep -vE '^[^:]+:[0-9]+:[[:space:]]*//' || true
)

if [ -n "$hits" ]; then
  echo "The /store route belongs to internal/access; use internal/access instead:" >&2
  printf '%s\n' "$hits" >&2
  exit 1
fi
echo "store route check: OK"
