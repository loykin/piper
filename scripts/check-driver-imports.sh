#!/usr/bin/env bash
# Driver import rule (docs/architecture/overview.md P6,
# docs/playbooks/backend/package-layout.md#driver-import-rule): domain
# packages do not depend on runtime drivers. A driver is a package that runs
# workloads on one runtime (a subprocess, the Docker daemon, the K8s API);
# a domain package reaches a runtime only through the driver contract it
# owns (pipelinedriver.Driver, notebook.Driver, serving.Driver,
# queue.ExecutionBackend, …), and a composition root picks the
# implementation. Checked on the transitive non-test dependencies
# (go list -deps) of every package in the module.
#
# Test files are not checked: a domain test may drive a real driver.
set -euo pipefail
cd "$(dirname "$0")/.."

module=$(go list -m)

# Runtime drivers: the implementations behind each driver contract (hostserver
# has the life of the notebook servers and services of the host), the
# pipeline backends and runtimes that compose them, and the Docker client
# they share.
driver_pattern="^$module/internal/("
driver_pattern+="pipeline/pipelinedriver/(baremetal|docker|k8slauncher)"
driver_pattern+="|hostserver"
driver_pattern+="|notebook/notebookdriver"
driver_pattern+="|notebook/dispatch"
driver_pattern+="|serving/servingdriver"
driver_pattern+="|serving/dispatch"
driver_pattern+="|viewer/driver"
driver_pattern+="|pipelinedispatch|directruntime|k8sruntime|docker"
driver_pattern+=")(/|$)"

# Composition roots: the only packages that may pick a runtime driver.
# internal/execplane composes the runtimes (runtime_composition.go);
# internal/app, the root package, cmd/ and examples/ build on it.
root_pattern="^$module(/internal/execplane|/internal/app|/cmd/.*|/examples/.*)?$"

listing=$(go list -f '{{.ImportPath}} {{join .Deps " "}}' ./...)

status=0
while read -r pkg deps; do
  if grep -qE "$driver_pattern" <<<"$pkg" || grep -qE "$root_pattern" <<<"$pkg"; then
    continue
  fi
  hits=$(tr ' ' '\n' <<<"$deps" | grep -E "$driver_pattern" || true)
  if [ -n "$hits" ]; then
    echo "$pkg must not depend on runtime drivers:" >&2
    printf '  %s\n' $hits >&2
    status=1
  fi
done <<<"$listing"

if [ "$status" -ne 0 ]; then
  echo "Domain packages reach a runtime only through their driver contract; only internal/execplane composes drivers. See docs/playbooks/backend/package-layout.md#driver-import-rule" >&2
  exit 1
fi
echo "driver import check: OK"
