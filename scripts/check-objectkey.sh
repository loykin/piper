#!/usr/bin/env bash
# Fails when Go code outside internal/objectkey builds a storage key or a
# local path derived from one (docs/design/project-isolation.md §1, S4b).
#
# Checked in non-test .go files (tracked and untracked):
#   1. a string literal that starts with "projects/" or "snapshots/" — a
#      storage key prefix (URL routes start with "/" and are not matched);
#   2. the literal "/runs/" or "runs/" — the run segment of a key;
#   3. filepath.Join(...OutputDir..., ...RunID...) — a run's local path.
# Comment lines are ignored. _test.go files and docs are not checked.
set -euo pipefail
cd "$(dirname "$0")/.."

# Allowlist: file:pattern pairs, each with its reason. Keep it minimal.
#   internal/membertunnel/remote.go "/runs/" — the HTTP route path of the
#     artifact download relayed to a Member, not a storage key.
allow=(
  'internal/membertunnel/remote.go:.*"/runs/" \+ url\.PathEscape\(runID\)'
)

scope=(-- '*.go' ':!*_test.go' ':!internal/objectkey/')

hits=$(
  {
    git grep --untracked -nE '"(projects|snapshots)/|"/?runs/"' "${scope[@]}" || true
    git grep --untracked -niE 'filepath\.Join\(.*outputdir.*runid|filepath\.Join\(.*runid.*outputdir' "${scope[@]}" || true
  } | grep -vE '^[^:]+:[0-9]+:[[:space:]]*//' || true
)

for pattern in "${allow[@]}"; do
  hits=$(printf '%s\n' "$hits" | grep -vE "$pattern" || true)
done
hits=$(printf '%s\n' "$hits" | sed '/^$/d')

if [ -n "$hits" ]; then
  echo "Storage keys and paths derived from them must be built with internal/objectkey:" >&2
  printf '%s\n' "$hits" >&2
  exit 1
fi
echo "objectkey check: OK"
