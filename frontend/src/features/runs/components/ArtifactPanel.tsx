// runs feature — Artifact panel component
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { PanelTemplate } from '@loykin/designkit'
import { artifactDownloadURL } from '../api'
import { useOpenViewer } from '@/features/viewers/hooks'
import { useCan } from '@/features/projects/access'
import { taskImage } from '@/features/pipelines/editor'
import { FilePreviewDialog, type PreviewFile } from '@/shared/components/FilePreviewDialog'
import { useNavigate } from '@/lib/router'
import type { ArtifactEntry, Run, StepArtifacts } from '../types'
import { fmtBytes, fmtDate } from '@/lib/format'

const viewerLabel: Record<string, string> = {
  tensorboard: 'Open TensorBoard',
  html:        'Open Report',
  table:       'Preview Table',
  image:       'View Image',
}

interface OpenButtonProps {
  runId: string
  step: string
  art: ArtifactEntry
}

function OpenButton({ runId, step, art }: OpenButtonProps) {
  const label = viewerLabel[art.type ?? ''] ?? `Open ${art.type}`
  const { mutate, isPending } = useOpenViewer(runId, step, art.name)
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      disabled={isPending}
      onClick={() => mutate({ type: art.type! })}
      className="h-6 px-2 text-xs"
    >
      {isPending ? 'Opening…' : label}
    </Button>
  )
}

interface ArtifactPanelProps {
  projectId: string
  run: Run
  artifacts: StepArtifacts[]
}

export function ArtifactPanel({ projectId, run, artifacts }: ArtifactPanelProps) {
  const [preview, setPreview] = useState<PreviewFile | null>(null)
  const navigate = useNavigate()
  const can = useCan()

  if (artifacts.length === 0) return null

  // The deploy form offers successful runs only.
  const canDeploy = can('POST /services') && run.status === 'success'

  function deploy(step: string, artifact: string) {
    const source = new URLSearchParams({ pipeline: run.pipeline_name, run: run.id, step, artifact, image: taskImage(run.pipeline_yaml, step) })
    void navigate(`/projects/${projectId}/serving/new?${source.toString()}`)
  }

  return (
    <>
      <PanelTemplate title="Artifacts" className="mb-4 h-auto rounded-lg border border-border" bodyClassName="p-0">
        <div className="divide-y divide-border">
          {artifacts.map((sa) =>
            sa.artifacts.map((art) => (
              <div key={`${sa.step}/${art.name}`} className="px-4 py-3">
                <div className="mb-2 flex items-center gap-2">
                  <span className="rounded bg-muted px-2 py-0.5 font-mono text-xs text-muted-foreground">{sa.step}</span>
                  <span className="text-sm font-medium text-foreground">{art.name}</span>
                  <span className="text-xs text-muted-foreground">({art.files.length} file{art.files.length !== 1 ? 's' : ''})</span>
                  {art.type ? <OpenButton runId={run.id} step={sa.step} art={art} /> : null}
                  {canDeploy && (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      aria-label={`Deploy ${sa.step}/${art.name}`}
                      onClick={() => deploy(sa.step, art.name)}
                      className="h-6 px-2 text-xs"
                    >
                      Deploy
                    </Button>
                  )}
                </div>
                <div className="space-y-1">
                  {art.files.map((f) => {
                    const url = artifactDownloadURL({ projectId, runId: run.id, step: sa.step, artifact: art.name, filePath: f.path })
                    return (
                      <div key={f.path} className="flex items-center justify-between rounded px-2 py-1 hover:bg-accent">
                        <span className="font-mono text-xs text-muted-foreground">{f.path}</span>
                        <div className="flex items-center gap-4">
                          <span className="text-xs text-muted-foreground">{fmtBytes(f.size)}</span>
                          <span className="text-xs text-muted-foreground">{fmtDate(f.modified_at)}</span>
                          <a
                            href={url}
                            download
                            className="text-xs text-primary hover:text-primary/80"
                          >
                            Download
                          </a>
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            onClick={() => setPreview({ title: `${sa.step}/${art.name}/${f.path}`, url, size: f.size })}
                            className="h-auto px-1 py-0 text-xs"
                          >
                            Preview
                          </Button>
                        </div>
                      </div>
                    )
                  })}
                </div>
              </div>
            ))
          )}
        </div>
      </PanelTemplate>

      <FilePreviewDialog file={preview} onClose={() => setPreview(null)} />
    </>
  )
}
