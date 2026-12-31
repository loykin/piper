#!/usr/bin/env bash
# Deleting old data has one owner for each part
# (docs/architecture/components.md, retention-deletion):
#   - internal/projectfiles alone knows which folders and objects a run, a stored
#     file or a project has. Another place that deletes them forgets one.
#   - internal/rundelete chooses runs and imports nothing that uses a run; who
#     holds one is the execution store's answer (Repos.MarkDue).
#   - internal/retention runs jobs and imports nothing that has data: only
#     settings and redact, to tell what the last pass did.
# _test.go files are not checked.
set -euo pipefail
cd "$(dirname "$0")/.."

fail=0
hits=$(git grep --untracked -nE 'storage\.DeletePath\(|RemoveAll\(objectkey\.|(DeletePrefix\(.*objectkey\.(Project|Run)\()' \
  -- '*.go' ':!*_test.go' ':!internal/projectfiles/' || true)
if [ -n "$hits" ]; then
  echo "Delete stored files, and the folders of a run or project, through internal/projectfiles:" >&2
  printf '%s\n' "$hits" >&2
  fail=1
fi
hits=$(git grep --untracked -nE '"github.com/loykin/piper/internal/(serving|tensorboard|notebook|storage|store|projectfiles|runlifecycle|execplane)["/]' \
  -- 'internal/rundelete/*.go' ':!*_test.go' || true)
hits+=$(git grep --untracked -nE '"github.com/loykin/piper/' -- 'internal/retention/*.go' ':!*_test.go' | grep -vE 'piper/internal/(settings|redact)"' || true)
if [ -n "$hits" ]; then
  echo "rundelete and retention must not know this:" >&2
  printf '%s\n' "$hits" >&2
  fail=1
fi
[ "$fail" = 0 ] || exit 1
echo "delete check: OK"
