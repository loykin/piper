import { useEffect, useRef, useState } from 'react'
import { Checkbox, FormField, WorkbenchBodyTemplate } from '@loykin/designkit'
import { ArrowDown, ArrowUp, FolderOpen, Plus, Trash2, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { ShellMirror } from '@/components/ui/shell-mirror'
import { EnvVarEditor } from '@/features/credentials/components/EnvVarEditor'
import { emptyEnvVarDraft } from '@/shared/env'
import { commandText, shellCommand, type PipelineStepDraft } from '../../editor'
import { runtimeLabel } from '@/features/system/runtime'
import { applyPreparePreset, emptyPair, SOURCE_LABELS, taskNameProblem, withReusePrepare } from '../../editorModel'
import type { TemplateDraftEditor } from '../../useTemplateDraft'
import { DepBrowseDropdown, FileBrowseDropdown } from './BrowseDropdowns'
import { PairSection } from './PairSection'
import { ReadNotebookParams } from './ReadNotebookParams'

/** The task's name, which other tasks refer to: a typed name counts on blur or Enter, and one that is refused goes back. */
function TaskNameField({ task, index, draft }: { task: PipelineStepDraft; index: number; draft: TemplateDraftEditor }) {
  const [name, setName] = useState(task.name)
  const [problem, setProblem] = useState('')
  function commit() {
    if (name.trim() === task.name) return
    const refusal = taskNameProblem(draft.tasks, index, name)
    setProblem(refusal)
    if (refusal) setName(task.name)
    else draft.renameTask(index, name)
  }
  return (
    <FormField label="Task Name" htmlFor="task-name" error={problem}>
      <Input
        id="task-name"
        value={name}
        onChange={e => { setName(e.target.value); setProblem('') }}
        onBlur={commit}
        onKeyDown={e => { if (e.key === 'Enter') commit() }}
      />
    </FormField>
  )
}

/** The editor's right pane: every field of the step being edited. */
export function TaskEditorPane({
  task, index, taskCount, draft, gitSource, volumeId, volumeFiles, runtime, onClose,
}: {
  task: PipelineStepDraft
  /** The installation's runtime; prepare presets follow its environment. */
  runtime: string
  index: number
  taskCount: number
  draft: TemplateDraftEditor
  /** The files come from a git repository, not a notebook volume. */
  gitSource: boolean
  /** The notebook volume the files come from; empty for none. */
  volumeId: string
  volumeFiles: string[]
  onClose: () => void
}) {
  const {
    updateTask, updateTaskDriver, addRow, updateRow, removeRow, removeTask, moveTask,
  } = draft
  const canBrowse = !!volumeId
  const [fileBrowserOpen, setFileBrowserOpen] = useState(false)
  const fileBrowserRef = useRef<HTMLDivElement>(null)
  const [depBrowseIndex, setDepBrowseIndex] = useState<number | null>(null)
  const depBrowseRef = useRef<HTMLDivElement>(null)
  const [browseQuery, setBrowseQuery] = useState('')

  // Close whichever file browser is open on a click outside it.
  useEffect(() => {
    if (!fileBrowserOpen && depBrowseIndex === null) return
    const handler = (e: MouseEvent) => {
      if (fileBrowserRef.current && !fileBrowserRef.current.contains(e.target as Node)) setFileBrowserOpen(false)
      if (depBrowseRef.current && !depBrowseRef.current.contains(e.target as Node)) setDepBrowseIndex(null)
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [fileBrowserOpen, depBrowseIndex])

  return (
      <div className="flex h-full flex-col">
        <div className="flex shrink-0 items-center justify-between border-b border-border px-4 py-3">
          <div>
            <h2 className="text-sm font-semibold">Task Editor</h2>
            <p className="truncate text-xs text-muted-foreground">{task.name}</p>
          </div>
          <div className="flex items-center gap-1">
            <IconButton icon={<ArrowUp />} label="Move Up" onClick={() => moveTask(index, -1)} disabled={index === 0} />
            <IconButton icon={<ArrowDown />} label="Move Down" onClick={() => moveTask(index, 1)} disabled={index === taskCount - 1} />
            <IconButton icon={<Trash2 />} label="Delete Task" onClick={() => removeTask(index)} className="text-destructive hover:bg-destructive/10" />
            <IconButton icon={<X />} label="Close" onClick={onClose} />
          </div>
        </div>

        <div className="flex-1 space-y-4 overflow-y-auto p-4">
          <TaskNameField task={task} index={index} draft={draft} />

          {(task.type === 'notebook' || task.type === 'python' || task.type === 'command') && (
            <FormField
              label={SOURCE_LABELS[task.type]}
              htmlFor="task-source"
              error={task.type !== 'command' && !task.sourcePath.trim() && `${SOURCE_LABELS[task.type]} is required.`}
              helperText={task.type === 'command' && (gitSource
                ? 'Optional. Passed to the command as $PIPER_SCRIPT_PATH. The command runs in the repository root either way.'
                : 'Copied from the notebook volume for the command to use, and passed as $PIPER_SCRIPT_PATH. Leave empty to run without files.')}
            >
              <div ref={fileBrowserRef} className="relative">
                <div className="flex gap-1.5">
                  <Input
                    id="task-source"
                    value={task.sourcePath}
                    onChange={e => updateTask(index, { sourcePath: e.target.value })}
                    placeholder={task.type === 'notebook' ? 'workbook.ipynb' : task.type === 'python' ? 'scripts/train.py' : 'scripts'}
                    aria-invalid={(task.type === 'notebook' || task.type === 'python') && !task.sourcePath.trim()}
                  />
                  {canBrowse && (
                    <IconButton
                      icon={<FolderOpen />}
                      label="Browse Files in Volume"
                      onClick={() => { setBrowseQuery(''); setFileBrowserOpen(o => !o) }}
                    />
                  )}
                </div>
                {fileBrowserOpen && canBrowse && (task.type === 'command' ? (
                  <DepBrowseDropdown
                    files={volumeFiles}
                    query={browseQuery}
                    onQueryChange={setBrowseQuery}
                    onSelect={f => { updateTask(index, { sourcePath: f }); setFileBrowserOpen(false) }}
                  />
                ) : (
                  <FileBrowseDropdown
                    ext={task.type === 'notebook' ? '.ipynb' : '.py'}
                    files={volumeFiles.filter(f => f.endsWith(task.type === 'notebook' ? '.ipynb' : '.py'))}
                    query={browseQuery}
                    onQueryChange={setBrowseQuery}
                    onSelect={f => { updateTask(index, { sourcePath: f }); setFileBrowserOpen(false) }}
                  />
                ))}
              </div>
            </FormField>
          )}

          <FormField
            label="Prepare"
            htmlFor="task-prepare"
            helperText="One shell command per line, run in the task's work dir before Command — install dependencies here."
          >
            {(task.type === 'notebook' || task.type === 'python') && (
              <div className="flex gap-1.5">
                <Button variant="outline" size="sm" onClick={() => updateTask(index, applyPreparePreset(task, 'pip', runtime))}>
                  <Plus size={14} className="mr-1.5" /> pip
                </Button>
                <Button variant="outline" size="sm" onClick={() => updateTask(index, applyPreparePreset(task, 'uv', runtime))}>
                  <Plus size={14} className="mr-1.5" /> uv
                </Button>
              </div>
            )}
            <ShellMirror
              value={task.prepare.join('\n')}
              onChange={e => updateTask(index, { prepare: e.target.value.split('\n') })}
              minHeight="4rem"
              placeholder={'python3 -m pip install -r requirements.txt'}
            />
          </FormField>

          {(runtime === 'baremetal' || task.reusePrepare) && (
            <div>
              <Label className="flex items-center gap-2 text-sm font-normal">
                <Checkbox
                  checked={task.reusePrepare}
                  onCheckedChange={checked => updateTask(index, withReusePrepare(task, checked === true))}
                />
                Reuse the Prepared Environment
              </Label>
              <p className="mt-1 text-xs text-muted-foreground">
                Prepare runs again only when its lines, the files they name or their programs change. It must install
                into <code>$PIPER_PREPARED_DIR</code>.
              </p>
            </div>
          )}

          <FormField
            label="Command"
            htmlFor="task-command"
            helperText="Shell commands, as in a terminal. The task fails at the first line that fails."
          >
            <ShellMirror
              value={commandText(task.command)}
              onChange={e => updateTask(index, { command: shellCommand(e.target.value) })}
              placeholder={'python3 train.py'}
            />
          </FormField>

          {(task.type === 'notebook' || task.type === 'python') && (
            <div>
              <div className="mb-2 flex items-center justify-between">
                <Label>Source Dependencies</Label>
                <Button variant="outline" size="sm" onClick={() => addRow(index, 'deps', '')}><Plus size={14} className="mr-1.5" /> Add</Button>
              </div>
              {task.deps.length === 0 ? (
                <p className="text-sm text-muted-foreground">No extra files or directories. Entry point only.</p>
              ) : (
                <div className="space-y-2">
                  {task.deps.map((dep, di) => {
                    const isBrowseOpen = depBrowseIndex === di
                    return (
                      <div key={di} ref={isBrowseOpen ? depBrowseRef : null} className="relative">
                        <div className="flex gap-2">
                          <Input
                            value={dep}
                            placeholder="models/  or  utils/helper.py"
                            onChange={e => updateRow(index, 'deps', di, () => e.target.value)}
                          />
                          {canBrowse && (
                            <IconButton
                              icon={<FolderOpen />}
                              label="Browse Volume Files"
                              onClick={() => { setBrowseQuery(''); setDepBrowseIndex(open => open === di ? null : di) }}
                            />
                          )}
                          <IconButton icon={<Trash2 />} label="Remove" onClick={() => removeRow(index, 'deps', di)} className="text-destructive hover:bg-destructive/10" />
                        </div>
                        {isBrowseOpen && (
                          <DepBrowseDropdown
                            files={volumeFiles}
                            query={browseQuery}
                            onQueryChange={setBrowseQuery}
                            onSelect={f => { updateRow(index, 'deps', di, () => f); setDepBrowseIndex(null) }}
                          />
                        )}
                      </div>
                    )
                  })}
                </div>
              )}
              <p className="mt-2 text-sm text-muted-foreground">Append <code>/</code> for directories (e.g. <code>models/</code>). All contents are included in the snapshot.</p>
            </div>
          )}

          <PairSection
            label="Parameters"
            help={<>
              The command reads each as <code>$PIPER_PARAM_name</code>.
              {task.type === 'notebook' && <> In the notebook, give the cell with the default values the tag <code>parameters</code>: the values here are set right after it. Without the tag they are set at the top, and the notebook&apos;s own values replace them.</>}
            </>}
            emptyText="No parameters."
            keyPlaceholder="name"
            items={task.params}
            onAdd={() => addRow(index, 'params', emptyPair())}
            onRemove={i => removeRow(index, 'params', i)}
            onUpdate={(i, patch) => updateRow(index, 'params', i, row => ({ ...row, ...patch }))}
          />
          {task.type === 'notebook' && volumeId && (
            <ReadNotebookParams
              key={task.sourcePath}
              volumeId={volumeId}
              path={task.sourcePath}
              params={task.params}
              onChange={params => updateTask(index, { params })}
            />
          )}

          <EnvVarEditor
            label="Environment"
            emptyText="No env overrides."
            items={task.env}
            onAdd={() => addRow(index, 'env', emptyEnvVarDraft())}
            onRemove={i => removeRow(index, 'env', i)}
            onUpdate={(i, patch) => updateRow(index, 'env', i, row => ({ ...row, ...patch }))}
          />

          <PairSection
            label="Inputs"
            help={<>Outputs of the tasks connected before this one. The command finds each in the folder <code>$PIPER_INPUT_DIR/name</code>.</>}
            emptyText="No inputs."
            keyPlaceholder="name"
            valuePlaceholder="task/output"
            valueSuggestions={draft.tasks.filter(t => task.dependsOn.includes(t.name)).flatMap(t => t.outputs.map(output => `${t.name}/${output.name}`))}
            items={task.inputs.map(input => ({ key: input.name, value: input.from }))}
            onAdd={() => addRow(index, 'inputs', { name: '', from: '' })}
            onRemove={i => removeRow(index, 'inputs', i)}
            onUpdate={(i, { key, value }) => updateRow(index, 'inputs', i, row => ({ name: key ?? row.name, from: value ?? row.from }))}
          />

          <PairSection
            label="Outputs"
            help={<>Files or folders to keep, as paths under <code>$PIPER_OUTPUT_DIR</code>. Later tasks can take them as inputs, and a service can serve one as its model. Numbers go to <code>$PIPER_OUTPUT_DIR/.metrics.json</code> as a JSON object instead, and show as the run&apos;s metrics.</>}
            emptyText="No outputs."
            keyPlaceholder="name"
            valuePlaceholder="file or folder"
            items={task.outputs.map(output => ({ key: output.name, value: output.path }))}
            onAdd={() => addRow(index, 'outputs', { name: '', path: '' })}
            onRemove={i => removeRow(index, 'outputs', i)}
            onUpdate={(i, { key, value }) => updateRow(index, 'outputs', i, row => ({ name: key ?? row.name, path: value ?? row.path }))}
          />

          <WorkbenchBodyTemplate.Section title="Runtime" className="p-0">
            <FormField
              label="Runtime"
              htmlFor="task-runtime"
              helperText={(runtime === 'k8s' || runtime === 'docker') && 'Leave the fields below empty to use the pipeline defaults.'}
            >
              <p id="task-runtime" className="text-sm text-foreground">{runtime ? runtimeLabel(runtime) : 'Loading…'}</p>
            </FormField>
            {runtime === 'k8s' && (
              <div className="grid gap-3 sm:grid-cols-2">
                <FormField label="Container Image" htmlFor="task-k8s-image">
                  <Input
                    id="task-k8s-image"
                    value={task.driver.k8sImage}
                    onChange={e => updateTaskDriver(index, { k8sImage: e.target.value })}
                  />
                </FormField>
                <FormField label="Namespace" htmlFor="task-k8s-namespace">
                  <Input
                    id="task-k8s-namespace"
                    value={task.driver.k8sNamespace}
                    onChange={e => updateTaskDriver(index, { k8sNamespace: e.target.value })}
                  />
                </FormField>
              </div>
            )}
            {runtime === 'docker' && (
              <FormField label="Container Image" htmlFor="task-docker-image">
                <Input
                  id="task-docker-image"
                  value={task.driver.dockerImage}
                  onChange={e => updateTaskDriver(index, { dockerImage: e.target.value })}
                />
              </FormField>
            )}
          </WorkbenchBodyTemplate.Section>

          <div className="grid grid-cols-3 gap-3">
            <FormField label="CPU" htmlFor="task-cpu">
              <Input id="task-cpu" value={task.cpu} onChange={e => updateTask(index, { cpu: e.target.value })} placeholder="500m" />
            </FormField>
            <FormField label="Memory" htmlFor="task-memory">
              <Input id="task-memory" value={task.memory} onChange={e => updateTask(index, { memory: e.target.value })} placeholder="1Gi" />
            </FormField>
            <FormField label="GPU" htmlFor="task-gpu">
              <Input id="task-gpu" value={task.gpu} onChange={e => updateTask(index, { gpu: e.target.value })} placeholder="1" />
            </FormField>
          </div>
        </div>
      </div>
  )
}
