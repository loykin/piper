#!/usr/bin/env bash
# Host server rule (docs/playbooks/backend/runtime-drivers.md, "Lifecycle and
# reporting"): the life of a notebook server, a service or a TensorBoard on docker and baremetal
# is in internal/hostserver, once. A package of theirs that waits for a container
# or supervises a process has begun a second one.
set -euo pipefail
cd "$(dirname "$0")/.."

if git grep --untracked -nE 'ContainerWait|ProcessSupervisor' -- 'internal/notebook/*.go' 'internal/serving/*.go' 'internal/tensorboard/*.go' 'internal/folderserver/*.go'; then
  echo "Only internal/hostserver watches the servers of this host; a driver adds what to run. See docs/playbooks/backend/runtime-drivers.md#lifecycle-and-reporting" >&2
  exit 1
fi
echo "host server check: OK"
