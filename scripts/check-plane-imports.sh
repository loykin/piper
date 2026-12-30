#!/usr/bin/env bash
# Plane import rule (docs/design/control-execution-split.md §1,
# docs/playbooks/backend/package-layout.md): the control plane reaches the
# execution plane only through the Member boundary (internal/membertunnel,
# internal/memberclient, internal/projectclient), and the execution plane
# never reads control-plane state. Checked on the transitive non-test
# dependencies (go list -deps) of each plane's composition root:
#
#   internal/controlplane must not depend on internal/execplane or any
#   execution domain package;
#   internal/execplane must not depend on internal/controlplane, internal/auth or
#   internal/federation.
#
# Test files are not checked: a plane's tests may build the other plane to
# drive it through the real boundary.
set -euo pipefail
cd "$(dirname "$0")/.."

module=$(go list -m)

# Execution domain packages: the runtime, queue, run lifecycle, workload
# access, the artifact store and the execution domains with their handlers.
execution_patterns=(
  "^$module/internal/execplane(/|$)"
  "^$module/internal/queue(/|$)"
  "^$module/internal/access(/|$)"
  "^$module/internal/runlifecycle(/|$)"
  "^$module/internal/store/execstore(/|$)"
  "^$module/internal/storage(/|$)"
  "^$module/internal/notebook(/|$)"
  "^$module/internal/serving(/|$)"
  "^$module/internal/tensorboard(/|$)"
  "^$module/internal/history(/|$)"
  "^$module/internal/template(/|$)"
  "^$module/internal/schedule(/|$)"
  "^$module/internal/pipeline/run(/|$)"
  "^$module/internal/experimentchart(/|$)"
  "^$module/internal/statsapi(/|$)"
)

# Control-plane packages: users and auth, the federation directory and the
# control plane's own store.
control_patterns=(
  "^$module/internal/controlplane(/|$)"
  "^$module/internal/store/controlstore(/|$)"
  "^$module/internal/auth(/|$)"
  "^$module/internal/federation(/|$)"
)

status=0
check() {
  local root=$1
  shift
  local deps
  deps=$(go list -deps "./$root")
  for pattern in "$@"; do
    local hits
    hits=$(grep -E "$pattern" <<<"$deps" | grep -vE "^$module/$root$" || true)
    if [ -n "$hits" ]; then
      echo "$root must not depend on:" >&2
      printf '  %s\n' $hits >&2
      echo "  (via: go list -deps ./$root)" >&2
      status=1
    fi
  done
}

check internal/controlplane "${execution_patterns[@]}"
check internal/execplane "${control_patterns[@]}"

if [ "$status" -ne 0 ]; then
  echo "The planes meet only at the Member boundary; see docs/playbooks/backend/package-layout.md#plane-import-rule" >&2
  exit 1
fi
echo "plane import check: OK"
