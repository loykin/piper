#!/usr/bin/env bash
# Fails when code outside the runtime's owners branches on a runtime name
# (docs/architecture/overview.md §9 checklist item 5, P5). The runtime is
# chosen once, in internal/execplane/runtime_composition.go; a runtime
# difference is a method or value on the owner's interface, provided by each
# implementation and picked there. Drivers pass manifest.RuntimeX as a value
# (manifest.ValidateRuntimePlacement); they never compare against one.
#
# Go (non-test .go files, tracked and untracked; comment lines ignored):
#   1. a runtime name as a string literal: "baremetal", "docker", "k8s",
#      "kubernetes", "process" (struct tags ignored);
#   2. a comparison or case against a runtime-name constant
#      (Runtime|Infrastructure|Mode|PrepareBackend)(K8s|Docker|Baremetal|Process);
#   3. a comparison of, or switch on, Runtime.Type, Placement.Runtime or
#      .Infrastructure (presence checks against "" are allowed).
# Frontend (frontend/src *.ts/*.tsx, tests and openapi.gen.ts excluded;
# comment lines ignored): runtime.type / runtime?.type, or a runtime name as a
# string literal. Only the authoring forms, which write manifest blocks named
# after runtimes, may read the owned runtime.
set -euo pipefail
cd "$(dirname "$0")/.."

comment='^[^:]+:[0-9]+:[[:space:]]*(//|/\*|\*)'

# Go allow-list: the runtime's owners.
go_allow=(
  # The names themselves and ValidateRuntimePlacement.
  ':!internal/manifest/runtime.go'
  # Composition: the one place that picks an implementation per runtime.
  ':!internal/execplane/runtime_composition.go'
  # Config validation of runtime.* (library config).
  ':!internal/execplane/config.go'
  # Config validation of runtime.* (server YAML).
  ':!cmd/piper/config/validate.go'
  # The CLI building the library RuntimeConfig from the server YAML.
  ':!cmd/piper/commands/config.go'
)

N='(Runtime|Infrastructure|Mode|PrepareBackend)(K8s|Docker|Baremetal|Process)([^A-Za-z0-9_]|$)'
go_hits=$(
  {
    git grep --untracked -nE '"(baremetal|docker|k8s|kubernetes|process)"' -- '*.go' ':!*_test.go' "${go_allow[@]}" \
      | grep -vE '`[a-z_]+:"' || true
    git grep --untracked -nE "(==|!=)[[:space:]]*([A-Za-z_]+\.)?$N|^[[:space:]]*case[[:space:]].*$N" -- '*.go' ':!*_test.go' "${go_allow[@]}" || true
    git grep --untracked -nE '(Runtime\.Type|Placement\.Runtime|\.Infrastructure)[[:space:]]*(==|!=)|(==|!=)[[:space:]]*[A-Za-z_.]*(Runtime\.Type|Placement\.Runtime)|switch[^{]*(Runtime\.Type|Placement\.Runtime|Infrastructure)' -- '*.go' ':!*_test.go' "${go_allow[@]}" \
      | grep -vE '(==|!=)[[:space:]]*""' || true
  } | grep -vE "$comment" | sort -u || true
)

# Frontend allow-list: authoring forms (manifest blocks are named after
# runtimes) and the settings type that carries runtime.type.
fe_allow=(
  ':!frontend/src/features/pipelines/editorModel.ts'
  # Writes the example's manifest for the owned runtime, as the editor does.
  ':!frontend/src/features/pipelines/example.ts'
  ':!frontend/src/features/pipelines/components/editor/TaskEditorPane.tsx'
  ':!frontend/src/pages/pipelines/PipelineEditorPage.tsx'
  ':!frontend/src/features/pipelines/components/editor/TemplateEditor.tsx'
  ':!frontend/src/features/notebooks/editor.ts'
  ':!frontend/src/features/notebooks/components/NotebookLaunchForm.tsx'
  ':!frontend/src/pages/notebooks/NotebookCreatePage.tsx'
  ':!frontend/src/features/serving/editor.ts'
  ':!frontend/src/features/serving/components/DeployForm.tsx'
  ':!frontend/src/features/tensorboard/editor.ts'
  ':!frontend/src/features/tensorboard/components/StartTensorBoardForm.tsx'
  # The parts the deploy form and the TensorBoard form are made of.
  ':!frontend/src/shared/workloadForm.ts'
  ':!frontend/src/shared/components/RuntimeFieldset.tsx'
  ':!frontend/src/features/system/components/OwnedRuntime.tsx'
  ':!frontend/src/features/system/types.ts'
  # Display names, the same for every reader.
  ':!frontend/src/features/system/runtime.ts'
)
fe_hits=$(
  git grep --untracked -nE "runtime\??\.type|['\"](baremetal|docker|k8s|kubernetes|process)['\"]" \
    -- 'frontend/src/*.ts' 'frontend/src/*.tsx' \
    ':!*.test.ts' ':!*.test.tsx' ':!*.spec.ts' ':!*.spec.tsx' ':!frontend/src/**/openapi.gen.ts' \
    "${fe_allow[@]}" \
    | grep -vE "$comment" || true
)

status=0
if [ -n "$go_hits" ]; then
  echo "Runtime names are compared only where the runtime is chosen (internal/execplane/runtime_composition.go) or validated; put the difference behind the owner's interface:" >&2
  printf '%s\n' "$go_hits" >&2
  status=1
fi
if [ -n "$fe_hits" ]; then
  echo "Only authoring forms read the owned runtime; derive the rest from data:" >&2
  printf '%s\n' "$fe_hits" >&2
  status=1
fi
[ "$status" -eq 0 ] && echo "runtime name check: OK"
exit "$status"
