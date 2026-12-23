import { useMemo, useRef, useState, type DragEvent } from 'react'
import { HardDrive, Upload } from 'lucide-react'
import { PageTopBar, WorkbenchBodyTemplate, Tabs, TabsContent, TabsList, TabsTrigger } from '@loykin/designkit'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { YamlMirror } from '@/components/ui/yaml-mirror'
import { useNotebookVolumes, useVolumeFiles } from '@/features/notebooks/hooks'
import { useProjectId } from '@/features/projects/context'
import { errorMessage } from '@/lib/format'
import { useNavigate } from '@/lib/router'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { toneText } from '@/shared/status'
import { designable } from '../../draft'
import type { PipelineDefaultsDraft, PipelineSourceDraft, PipelineTaskType } from '../../editor'
import {
  TASK_LABELS, buildPositions, designLossMessage, draftProblems, runtimeLabel, type ActiveTab,
} from '../../editorModel'
import { useCreatePipeline } from '../../hooks'
import { useTemplateDraft } from '../../useTemplateDraft'
import PipelineCanvas from '../PipelineCanvas'
import { SubmitTemplateDialog } from './SubmitTemplateDialog'
import { TaskEditorPane } from './TaskEditorPane'
import { TaskIcon } from './TaskIcon'

/**
 * The template workbench: one draft (useTemplateDraft) edited as text in the
 * YAML tab or as a task graph in Design, and submitted as that text.
 * `initialYaml` is read once; mount it with a new key to open another text.
 */
export function TemplateEditor({ title, initialYaml, volumeId, source, serverRuntime }: {
  title: string
  initialYaml: string
  /** The source notebook volume, '' when the template has none. */
  volumeId: string
  /** The git source chosen for a new template. */
  source?: PipelineSourceDraft
  serverRuntime: string
}) {
  const navigate = useNavigate()
  const projectId = useProjectId()
  const { mutateAsync: createPipeline, isPending: submitting } = useCreatePipeline()
  const { data: volumes = [] } = useNotebookVolumes()
  const volumeFilesQuery = useVolumeFiles(volumeId)
  const volumeFiles = volumeFilesQuery.data?.files ?? []
  const volumeFilesStatus = volumeFilesQuery.isError ? 'unavailable' : volumeFilesQuery.data?.state ?? null
  const selectedVolume = volumes.find(v => v.id === volumeId) ?? null

  const editor = useTemplateDraft(initialYaml, source)
  const {
    draft, setYaml, editDesign,
    tasks, positions, setPositions, selectedId, setSelectedId, editingId, setEditingId,
    addTask, connectTasks, disconnectTasks,
  } = editor
  const canDesign = designable(draft)
  const gitSource = draft.design.source
  const hasSource = !!volumeId || !!gitSource
  // The model of a text Design cannot represent is incomplete; the server validates that text.
  const problem = useMemo(() => canDesign ? draftProblems(draft.design, serverRuntime)[0] ?? '' : '', [canDesign, draft.design, serverRuntime])

  const [activeTab, setActiveTab] = useState<ActiveTab>(canDesign ? 'design' : 'yaml')
  const [error, setError] = useState('')
  // Design shows what blocks a submit once asked (Validate, Submit) or when
  // it opens a typed text, not while a new template is still empty.
  const [designChecked, setDesignChecked] = useState(false)
  const [submitModalOpen, setSubmitModalOpen] = useState(false)
  const [resetKey, setResetKey] = useState(0)
  const draggingTaskTypeRef = useRef<PipelineTaskType | null>(null)
  const dragDropHandledRef = useRef(false)

  const editingIndex = tasks.findIndex(t => t.id === editingId)
  const editingTask = editingIndex >= 0 ? tasks[editingIndex] : null
  const canBrowse = !!volumeId
  const designProblem = designChecked && activeTab === 'design' ? problem : ''

  function canAddTask(type: PipelineTaskType) {
    return type === 'command' || hasSource
  }

  function updateDefaults(patch: Partial<PipelineDefaultsDraft>) {
    editDesign(design => ({ ...design, defaults: { ...design.defaults, ...patch } }))
  }

  function resetLayout() { setPositions(buildPositions(tasks)); setResetKey(k => k + 1) }
  function openTaskEditor(id: string) { setSelectedId(id); setEditingId(id) }

  /** Why Design cannot open the text; '' when it can. */
  function designRefusal(): string {
    return draft.parseError || (draft.difference !== null ? designLossMessage(draft.difference) : '')
  }

  function handleTabChange(nextTab: ActiveTab) {
    if (nextTab === activeTab) return
    const refusal = nextTab === 'design' ? designRefusal() : ''
    setError(refusal)
    if (refusal) return
    setDesignChecked(nextTab === 'design')
    setActiveTab(nextTab)
  }

  /** Shows what is wrong with the draft on the open tab; returns whether it can be submitted. */
  function check(): boolean {
    if (activeTab === 'design') {
      setError('')
      setDesignChecked(true)
      return !problem
    }
    setError(draft.parseError || problem)
    return !draft.parseError && !problem
  }

  async function confirmSubmit() {
    setError('')
    try {
      const created = await createPipeline({ yaml: draft.yaml, volume_id: volumeId || undefined })
      setSubmitModalOpen(false)
      void navigate(`/projects/${projectId}/pipelines?name=${encodeURIComponent(created.name)}`)
    } catch (err) {
      setError(errorMessage(err))
    }
  }

  function closeSubmitModal() {
    if (submitting) return
    setSubmitModalOpen(false)
    setError('')
  }

  function handlePaletteDragStart(event: DragEvent<HTMLButtonElement>, type: PipelineTaskType) {
    draggingTaskTypeRef.current = type
    dragDropHandledRef.current = false
    event.dataTransfer.setData('application/x-piper-step', type)
    event.dataTransfer.setData('text/plain', type)
    event.dataTransfer.effectAllowed = 'copy'
  }

  function handlePaletteDragEnd() {
    const type = draggingTaskTypeRef.current
    draggingTaskTypeRef.current = null
    if (!dragDropHandledRef.current && type) addTask(type, undefined, serverRuntime)
    dragDropHandledRef.current = false
  }

  return (
    <>
      <WorkbenchBodyTemplate
        topBar={<PageTopBar left={<PageCrumbs items={[title]} />} />}
        title={title}
        description="Build a Piper Pipeline YAML from a source workspace, a task canvas, and a separate YAML tab."
        actions={
          <>
            <Button variant="outline" size="sm" onClick={check}>Validate</Button>
            <Button size="sm" onClick={() => { if (check()) setSubmitModalOpen(true) }} disabled={submitting}>
              <Upload size={14} className="mr-1.5" /> Submit
            </Button>
          </>
        }
        leftPaneWidth={320}
        minLeftPaneWidth={240}
        maxLeftPaneWidth={440}
        rightPaneWidth={380}
        minRightPaneWidth={280}
        maxRightPaneWidth={520}
        leftPaneLabel="Task Palette"
        rightPaneLabel="Task Editor"
        leftPane={
          <div className="flex h-full flex-col">
            <div className="border-b border-border px-4 py-3">
              <label className="mb-1 block text-[11px] uppercase tracking-wider text-muted-foreground">Pipeline Name</label>
              <Input value={draft.design.name} disabled={!canDesign} onChange={e => editDesign(design => ({ ...design, name: e.target.value }))} />
            </div>
            <div className="space-y-4 overflow-y-auto p-4">
              <div>
               <h2 className="mb-3 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Runtime Defaults</h2>
               <div className="space-y-3">
                <div>
                  <label className="mb-1 block text-[11px] uppercase tracking-wider text-muted-foreground">Runtime</label>
                  <p className="text-sm text-foreground">{serverRuntime ? runtimeLabel(serverRuntime) : 'Loading…'}</p>
                  <p className="mt-1 text-xs text-muted-foreground">The one runtime this Piper installation runs on.</p>
                </div>
                {serverRuntime === 'k8s' && (
                  <>
                    <div>
                      <label className="mb-1 block text-[11px] uppercase tracking-wider text-muted-foreground">Container Image</label>
                      <Input value={draft.design.defaults.k8sImage} disabled={!canDesign} onChange={e => updateDefaults({ k8sImage: e.target.value })} />
                    </div>
                    <div>
                      <label className="mb-1 block text-[11px] uppercase tracking-wider text-muted-foreground">Namespace</label>
                      <Input value={draft.design.defaults.k8sNamespace} disabled={!canDesign} onChange={e => updateDefaults({ k8sNamespace: e.target.value })} />
                    </div>
                  </>
                )}
                {serverRuntime === 'docker' && (
                  <div>
                    <label className="mb-1 block text-[11px] uppercase tracking-wider text-muted-foreground">Container Image</label>
                    <Input value={draft.design.defaults.dockerImage} disabled={!canDesign} onChange={e => updateDefaults({ dockerImage: e.target.value })} />
                  </div>
                )}
               </div>
              </div>
              <div>
                <h2 className="mb-3 text-[11px] font-semibold uppercase tracking-wider text-muted-foreground">Task Palette</h2>
                <div className="space-y-2">
                  {(['notebook', 'python', 'command'] as PipelineTaskType[]).map(type => (
                    <Button
                      key={type}
                      type="button"
                      variant="outline"
                      disabled={!canDesign || !canAddTask(type)}
                      draggable={canDesign && canAddTask(type)}
                      onDragStart={e => handlePaletteDragStart(e, type)}
                      onDragEnd={handlePaletteDragEnd}
                      onClick={() => addTask(type, undefined, serverRuntime)}
                      className="h-auto w-full justify-between border-dashed py-3"
                    >
                      <div className="text-sm font-medium">{TASK_LABELS[type]}</div>
                      {<TaskIcon type={type} />}
                    </Button>
                  ))}
                </div>
                {!hasSource && (
                  <p className="mt-2 text-xs text-muted-foreground">
                    Notebook and Python tasks run a file from a source workspace, and this template has none. Start a new
                    template from a notebook volume or a git repository to use them.
                  </p>
                )}
              </div>
            </div>
          </div>
        }
        mainPane={
          <div className="flex h-full flex-col overflow-hidden">
            <div className="flex shrink-0 items-center gap-3 border-b border-border px-4 py-2.5">
              <HardDrive size={14} className="shrink-0 text-muted-foreground" />
              <div className="min-w-0 flex-1">
                <span className="text-xs text-muted-foreground">Source Workspace · </span>
                {selectedVolume ? (
                  <>
                    <span className="text-sm font-medium">{selectedVolume.label}</span>
                    <span className="ml-2 font-mono text-xs text-muted-foreground">{selectedVolume.work_dir}</span>
                  </>
                ) : gitSource ? (
                  <>
                    <span className="text-sm font-medium">{gitSource.credentialRef || 'auto-match'}</span>
                    <span className="ml-2 font-mono text-xs text-muted-foreground">{gitSource.repo}</span>
                    {gitSource.branch && <span className="ml-2 font-mono text-xs text-muted-foreground">{gitSource.branch}</span>}
                  </>
                ) : (
                  <span className="text-xs text-muted-foreground">None — commands only</span>
                )}
              </div>
              {canBrowse && volumeFilesStatus === 'transitioning' && (
                <span className="animate-pulse text-xs text-muted-foreground">Loading files…</span>
              )}
              {canBrowse && volumeFilesStatus === 'unavailable' && (
                <span className="text-xs text-destructive">Volume unavailable</span>
              )}
            </div>
            {(error || designProblem) && (
              <p className="shrink-0 border-b border-border bg-destructive/5 px-4 py-2 text-sm text-destructive">{error || designProblem}</p>
            )}

            <Tabs value={activeTab} onValueChange={value => handleTabChange(value as ActiveTab)} className="flex min-h-0 flex-1 flex-col">
              <TabsList variant="line" className="shrink-0 border-b border-border px-4">
                <TabsTrigger value="design">Design</TabsTrigger>
                <TabsTrigger value="yaml">YAML</TabsTrigger>
              </TabsList>

              <TabsContent value="design" className="min-h-0 flex-1 overflow-hidden p-3">
                <div className="flex h-full flex-col gap-3">
                  {draft.reformats && (
                    <p className={`shrink-0 text-xs ${toneText.warning}`}>
                      An edit here rewrites the YAML and drops its comments and formatting. Edit in the YAML tab to keep them.
                    </p>
                  )}
                  <div className="relative min-h-0 flex-1">
                    <div className="absolute right-2 top-2 z-10">
                      <Button variant="outline" size="sm" onClick={resetLayout}>Reset Layout</Button>
                    </div>
                    <PipelineCanvas
                      steps={tasks}
                      positions={positions}
                      selectedId={selectedId}
                      resetKey={resetKey}
                      onSelectStep={setSelectedId}
                      onDoubleClickStep={openTaskEditor}
                      onAddStep={(type, position) => { dragDropHandledRef.current = true; addTask(type, position, serverRuntime) }}
                      onMoveStep={(id, position) => setPositions(pos => ({ ...pos, [id]: position }))}
                      onConnectSteps={connectTasks}
                      onDisconnectSteps={disconnectTasks}
                    />
                  </div>
                </div>
              </TabsContent>

              <TabsContent value="yaml" className="min-h-0 flex-1 overflow-y-auto">
                <div className="p-4">
                  <div className="mb-3">
                    <h2 className="text-sm font-semibold">Pipeline YAML</h2>
                    <p className="text-xs text-muted-foreground">
                      This text is what gets submitted, as written. An edit in Design writes all of it anew.
                    </p>
                  </div>
                  <div className="space-y-3">
                    {draft.parseError ? (
                      <p className="text-sm text-destructive">{draft.parseError}</p>
                    ) : draft.difference !== null ? (
                      <p className={`text-xs ${toneText.warning}`}>
                        Design cannot preserve “{draft.difference}”, so edit this template here. Server validation runs on submit.
                      </p>
                    ) : problem ? (
                      <p className={`text-xs ${toneText.warning}`}>Not ready to submit: {problem}</p>
                    ) : (
                      <p className={`text-xs ${toneText.success}`}>YAML is ready for Design. Server validation runs on submit.</p>
                    )}
                    <YamlMirror
                      value={draft.yaml}
                      onChange={e => { setYaml(e.target.value); setError('') }}
                      className="min-h-136"
                    />
                  </div>
                </div>
              </TabsContent>
            </Tabs>
          </div>
        }
        rightPane={editingTask && canDesign ? (
          <TaskEditorPane
            key={editingTask.id}
            task={editingTask}
            index={editingIndex}
            taskCount={tasks.length}
            draft={editor}
            canBrowse={canBrowse}
            volumeFiles={volumeFiles}
            runtime={serverRuntime}
            onClose={() => setEditingId(null)}
          />
        ) : undefined}
      />

      <SubmitTemplateDialog
        open={submitModalOpen}
        workspace={selectedVolume}
        error={submitModalOpen ? error : undefined}
        submitting={submitting}
        onClose={closeSubmitModal}
        onConfirm={() => void confirmSubmit()}
      />
    </>
  )
}
