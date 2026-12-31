import { useMemo, useState } from 'react'
import { FormField } from '@loykin/designkit'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { errorMessage } from '@/lib/format'
import { DialogSubmitFooter } from '@/shared/components/DialogSubmitFooter'
import { usePipeline, useRunPipeline } from '../hooks'
import { paramHint, runParams, templateParams } from '../params'
import type { PipelineTemplate } from '../types'
import { ParamInput } from './ParamInput'

/**
 * Starts a run of a template version, with other parameter values where the
 * user enters them. Only those are sent; the server merges them with the template's.
 */
export function RunPipelineDialog({ template, onClose, onStarted }: {
  template: PipelineTemplate | null
  onClose: () => void
  onStarted: (runId: string) => void
}) {
  return (
    <Dialog open={!!template} onOpenChange={next => { if (!next) onClose() }}>
      <DialogContent className="max-w-md">
        {template && <RunBody key={template.id} template={template} onClose={onClose} onStarted={onStarted} />}
      </DialogContent>
    </Dialog>
  )
}

function RunBody({ template, onClose, onStarted }: {
  template: PipelineTemplate
  onClose: () => void
  onStarted: (runId: string) => void
}) {
  const run = useRunPipeline()
  // A row of the list has no YAML.
  const version = usePipeline(template.id)
  const yaml = version.data?.yaml
  const params = useMemo(() => yaml === undefined ? [] : templateParams(yaml), [yaml])
  const [name, setName] = useState('')
  const [entered, setEntered] = useState<Record<string, string>>({})

  function start() {
    if (run.isPending || yaml === undefined) return
    run.mutate(
      { id: template.id, req: { ...(name.trim() && { name }), params: runParams(params, entered) } },
      { onSuccess: result => onStarted(result.run_id) },
    )
  }

  return (
    <>
      <DialogHeader>
        <DialogTitle>Run {template.name} v{template.version}</DialogTitle>
        <DialogDescription>
          {yaml === undefined ? 'Loading the parameters…' : params.length === 0
            ? 'This template has no parameters.'
            : 'An empty field keeps the value of the template, shown in it. A value you enter goes to every task of this run.'}
        </DialogDescription>
      </DialogHeader>
      <form
        className="max-h-[50vh] space-y-3 overflow-y-auto"
        onSubmit={event => { event.preventDefault(); start() }}
      >
        <FormField label="Run Name" htmlFor="run-name">
          <Input id="run-name" className="h-8 text-sm" placeholder="Optional" value={name} onChange={event => setName(event.target.value)} />
        </FormField>
        {params.map(param => (
          <FormField key={param.name} label={param.name} htmlFor={`run-param-${param.name}`} helperText={paramHint(param, true) || undefined}>
            <ParamInput
              id={`run-param-${param.name}`}
              className="h-8 text-sm"
              param={param}
              placeholder={param.values.join(' / ')}
              value={entered[param.name] ?? ''}
              onChange={value => setEntered(current => ({ ...current, [param.name]: value }))}
            />
          </FormField>
        ))}
        {version.error && <p className="text-sm text-destructive">{errorMessage(version.error)}</p>}
        {run.error && <p className="text-sm text-destructive">{errorMessage(run.error)}</p>}
      </form>
      <DialogSubmitFooter verb="Start" noun="Run" pending={run.isPending || version.isPending} onCancel={onClose} onSubmit={start} />
    </>
  )
}
