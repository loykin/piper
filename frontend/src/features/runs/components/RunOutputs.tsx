import { lazy, Suspense, useMemo, useState, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { errorMessage } from '@/lib/format'
import { CatchBoundary } from '@/lib/router'
import { useProjectId } from '@/features/projects/context'
import { FilePreviewDialog } from '@/shared/components/FilePreviewDialog'
import { previewKind, readFile, type PreviewFile } from '@/shared/filePreview'
import { artifactDownloadURL } from '../api'
import { sideBySide } from '../chart'
import { plainChart } from '../chartBoard'
import { useRunsArtifacts } from '../hooks'
import { commonFiles, isOutputFile, isTableFile, type RunPart } from '../tables'
import type { Run } from '../types'
import { ChoiceSelect } from './ExperimentCharts'
import { RunParts, TableChart, type RunNames } from './RunTables'

// Few experiments need the markdown renderer.
const MarkdownText = lazy(() => import('@/shared/components/NotebookPreview').then(module => ({ default: module.MarkdownText })))
const TaggedOutputs = lazy(() => import('@/shared/components/NotebookPreview').then(module => ({ default: module.TaggedOutputs })))

const Note = ({ children }: { children: ReactNode }) => <p className="text-sm text-muted-foreground">{children}</p>

/** One run's file, read when it is shown. */
function Output({ file, onEnlarge }: { file: PreviewFile; onEnlarge: () => void }) {
  const query = useQuery({
    queryKey: ['file-preview', file.url, file.size, file.modified],
    queryFn: () => readFile(file),
    retry: false,
    staleTime: Infinity,
  })
  if (query.isError) return <Note>{errorMessage(query.error)}</Note>
  if (query.data === undefined) return <Note>Loading…</Note>
  if (previewKind(file.title) === 'image') {
    return (
      <button type="button" title="Enlarge" aria-label={`Enlarge ${file.title}`} className="block h-full w-full cursor-zoom-in" onClick={onEnlarge}>
        {/* A plot often has no background and black text. */}
        <img src={query.data} alt={file.title} className="mx-auto h-full max-w-full object-contain" style={{ background: 'white' }} />
      </button>
    )
  }
  return (
    <div className="h-full overflow-auto pr-1">
      {/* What a notebook holds may break its rendering, which must not take the page with it. */}
      <CatchBoundary getResetKey={() => query.data} errorComponent={() => <Note>This file could not be shown.</Note>}>
        <Suspense fallback={<Note>Loading…</Note>}>
          {previewKind(file.title) === 'notebook' ? <TaggedOutputs content={query.data} /> : <MarkdownText text={query.data} />}
        </Suspense>
      </CatchBoundary>
    </div>
  )
}

/** The same file of the first runs next to each other, as it is. */
export function OutputChart({ file, runs, height = 160, ...names }: { file: string; runs: Run[]; height?: number } & RunNames) {
  const projectId = useProjectId()
  const drawn = useMemo(() => sideBySide(runs, names.baselineId), [runs, names.baselineId])
  const lists = useRunsArtifacts(drawn)
  const [enlarged, setEnlarged] = useState<PreviewFile | null>(null)
  const parts = drawn.flatMap((run, i): RunPart<PreviewFile>[] => {
    const { data, error } = lists[i] ?? {}
    if (!data) return error ? [{ run: run.id, problem: `Failed to list the files: ${errorMessage(error)}` }] : []
    const [step, artifact, ...rest] = file.split('/')
    const filePath = rest.join('/')
    const found = data.find(item => item.step === step)?.artifacts?.find(item => item.name === artifact)?.files?.find(item => item.path === filePath)
    if (!found) return [{ run: run.id, problem: `The run has no file ${file}.` }]
    return [{ run: run.id, value: {
      title: `${names.labels[run.id]}: ${file}`, size: found.size, modified: found.modified_at,
      url: artifactDownloadURL({ projectId, runId: run.id, step, artifact, filePath }),
    } }]
  })
  return (
    <div className="flex h-full min-w-0 flex-col gap-2">
      {runs.length > drawn.length && <Note>The first {drawn.length} of {runs.length} runs of the table. Sort it to see others.</Note>}
      <RunParts runs={drawn} parts={parts} names={names} height={height} width={256}>{value => <Output file={value} onEnlarge={() => setEnlarged(value)} />}</RunParts>
      <FilePreviewDialog file={enlarged} onClose={() => setEnlarged(null)} />
    </div>
  )
}

/** Lets anybody put one file of the runs side by side. Which one is the page's to keep; nothing is read before. */
export function RunOutputs({ file, onFileChange, runs, ...names }: {
  file?: string
  onFileChange: (file: string) => void
  runs: Run[]
} & RunNames) {
  const lists = useRunsArtifacts(useMemo(() => sideBySide(runs, names.baselineId), [runs, names.baselineId]))
  const files = commonFiles(lists.flatMap(query => query.data ? [query.data] : []), isOutputFile)
  const shown = lists.filter(query => query.data).length
  const items = files.map(({ path, runs }) => ({ value: path, label: runs < shown ? `${path} (${runs} of ${shown} runs)` : path }))
  if (file && !files.some(({ path }) => path === file)) items.push({ value: file, label: file })
  if (items.length === 0) {
    return <Note>{lists.some(query => query.isPending) ? 'Loading…' : 'The runs kept no picture, table, Markdown file or notebook.'}</Note>
  }
  return (
    <div className="space-y-3">
      <ChoiceSelect id="output-file" label="File" value={file ?? null} placeholder="Select a file" items={items} onChange={onFileChange} />
      {file && (isTableFile(file)
        ? <TableChart spec={{ ...plainChart(file), file }} runs={runs} {...names} />
        : <OutputChart file={file} runs={runs} height={260} {...names} />)}
    </div>
  )
}
