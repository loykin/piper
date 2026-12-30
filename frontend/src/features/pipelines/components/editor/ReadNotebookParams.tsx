import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { toneText } from '@/shared/status'
import { useNotebookCells } from '@/features/notebooks/hooks'
import type { PipelineKeyValueDraft } from '../../editor'
import { mergeParams, notebookParams } from '../../notebookParams'

/** Adds the names and default values of the notebook's `parameters` cell to the task's parameters. */
export function ReadNotebookParams({ volumeId, path, params, onChange }: {
  volumeId: string
  path: string
  params: PipelineKeyValueDraft[]
  onChange: (params: PipelineKeyValueDraft[]) => void
}) {
  const cells = useNotebookCells(volumeId, 'parameters')
  const [result, setResult] = useState({ text: '', warning: false })

  async function read() {
    setResult({ text: '', warning: false })
    try {
      const sources = await cells.mutateAsync(path.trim())
      if (sources.length === 0) {
        setResult({ text: 'No cell of this notebook has the tag "parameters".', warning: true })
        return
      }
      const found = notebookParams(sources)
      const next = mergeParams(params, found.params)
      const added = next.length - mergeParams(params, []).length
      onChange(next)
      setResult({
        text: [
          `Added ${added} of the ${found.params.length + found.skipped.length} parameters in the notebook.`,
          found.params.length > added && 'Those already here kept their values.',
          found.skipped.length > 0 && `Not a plain number, boolean or text: ${found.skipped.join(', ')}.`,
        ].filter(Boolean).join(' '),
        warning: found.skipped.length > 0,
      })
    } catch (err) {
      setResult({ text: `Could not read the notebook: ${err instanceof Error ? err.message : String(err)}`, warning: true })
    }
  }

  return (
    <div className="mt-2 space-y-1">
      <Button variant="outline" size="sm" onClick={() => void read()} disabled={!path.trim() || cells.isPending}>
        {cells.isPending ? 'Reading…' : 'Read From Notebook'}
      </Button>
      {result.text && <p role="status" className={`text-sm ${result.warning ? toneText.warning : 'text-muted-foreground'}`}>{result.text}</p>}
    </div>
  )
}
