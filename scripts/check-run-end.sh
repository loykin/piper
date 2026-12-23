#!/usr/bin/env bash
# A run ends in one place (docs/architecture/components.md, Queue):
# Queue.endRunLocked writes the terminal status and emits what hangs on it
# (the run.completed/run.canceled event, notifications, MLflow finish,
# on-success deploy). run.Repository.FinalizeStatusCAS is the only method that
# writes a terminal status; a second caller would end a run without any of
# that, so this check fails on one. Use Queue.FailRun or Queue.Cancel instead.
# _test.go files are not checked.
set -euo pipefail
cd "$(dirname "$0")/.."

hits=$(git grep --untracked -nE '\.FinalizeStatusCAS\(' -- '*.go' ':!*_test.go' ':!internal/store/' || true)
if [ "$(printf '%s\n' "$hits" | grep -c .)" != 1 ] || [[ "$hits" != internal/queue/queue.go:* ]]; then
  echo "FinalizeStatusCAS must be called once, by Queue.endRunLocked:"
  printf '%s\n' "$hits"
  exit 1
fi

echo "run end check: OK"
