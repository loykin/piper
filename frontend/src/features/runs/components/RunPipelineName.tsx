import type { Run } from '../types'

/** A run's human name: its pipeline and, when it ran a template, the version. */
export function RunPipelineName({ run }: { run: Pick<Run, 'pipeline_name' | 'pipeline_version'> }) {
  return (
    <span className="flex min-w-0 items-baseline gap-1.5" title={run.pipeline_name}>
      <span className="truncate">{run.pipeline_name}</span>
      {run.pipeline_version != null && run.pipeline_version > 0 && (
        <span className="shrink-0 text-xs font-normal text-muted-foreground">v{run.pipeline_version}</span>
      )}
    </span>
  )
}
