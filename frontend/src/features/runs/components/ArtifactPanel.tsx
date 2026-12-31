// runs feature — Artifact panel component
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { PanelTemplate } from '@loykin/designkit'
import { artifactDownloadURL } from '../api'
import { useCan } from '@/features/projects/access'
import { taskImage } from '@/features/pipelines/editor'
import { isTensorBoardLog } from '@/shared/filePreview'
import { FilePreviewDialog } from '@/shared/components/FilePreviewDialog'
import type { PreviewFile } from '@/shared/filePreview'
import { useNavigate } from '@/lib/router'
import { filesDeletedText } from '../retention'
import type { Run, StepArtifacts } from '../types'
import { fmtBytes, fmtDate } from '@/lib/format'

interface ArtifactPanelProps {
  projectId: string
  run: Run
  artifacts: StepArtifacts[]
}

export function ArtifactPanel({ projectId, run, artifacts }: ArtifactPanelProps) {
  const [preview, setPreview] = useState<PreviewFile | null>(null)
  const navigate = useNavigate()
  const can = useCan()

  const deleted = filesDeletedText(run)
  if (deleted) {
    return (
      <PanelTemplate title="Artifacts" className="mb-4 h-auto rounded-lg border border-border">
        <p className="text-sm text-muted-foreground">{deleted}</p>
      </PanelTemplate>
    )
  }
  if (artifacts.length === 0) return null

  // The forms these buttons open offer successful runs only.
  const canDeploy = can('POST /services') && run.status === 'success'
  const canStartTensorBoard = can('POST /tensorboards') && run.status === 'success'

  /** Opens the form at `page` with the artifact filled in. */
  function openWith(page: string, step: string, artifact: string, more?: Record<string, string>) {
    const source = new URLSearchParams({ pipeline: run.pipeline_name, run: run.id, step, artifact, ...more })
    void navigate(`/projects/${projectId}/${page}/new?${source.toString()}`)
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
                  {canDeploy && (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      aria-label={`Deploy ${sa.step}/${art.name}`}
                      onClick={() => openWith('serving', sa.step, art.name, { image: taskImage(run.pipeline_yaml ?? '', sa.step) })}
                      className="h-6 px-2 text-xs"
                    >
                      Deploy
                    </Button>
                  )}
                  {canStartTensorBoard && art.files.some(f => isTensorBoardLog(f.path)) && (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      aria-label={`TensorBoard ${sa.step}/${art.name}`}
                      onClick={() => openWith('tensorboards', sa.step, art.name)}
                      className="h-6 px-2 text-xs"
                    >
                      TensorBoard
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
