import { PanelTemplate } from '@loykin/designkit'
import { cn } from '@/lib/utils'
import { usePipelines } from '@/features/pipelines/hooks'
import type { PipelineTemplate } from '@/features/pipelines/types'
import { lastByPerson, lineDiff, runChanges } from '@/features/pipelines/versions'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { toneText } from '@/shared/status'

/** The version to compare `version` with, read only for one that an agent saved. */
function useCompared(version: PipelineTemplate) {
  const versions = usePipelines(version.client_id ? version.name : undefined, undefined, !!version.client_id)
  return { versions, before: versions.data && lastByPerson(versions.data, version) }
}

/** Above the decision: that an agent wrote what is about to run, and what of it is new. */
export function AgentVersionNotice({ version }: { version: PipelineTemplate }) {
  const { versions, before } = useCompared(version)
  if (!version.client_id) return null
  if (versions.isError) return <QueryErrorNotice message="Failed to load the earlier versions to compare with" error={versions.error} onRetry={() => void versions.refetch()} />
  if (!versions.data) return <p className="mt-3 text-xs text-muted-foreground">Comparing with the earlier versions…</p>
  const changes = runChanges(before?.yaml, version.yaml)
  return (
    <div className="mt-3 space-y-2 rounded-md border border-warning/50 p-3" role="note" aria-label="Saved by an Agent">
      <p className={cn('text-sm font-medium', toneText.warning)}>The agent {version.client_id} saved this version.</p>
      <p className="text-xs text-muted-foreground">
        {before ? `Compared with v${before.version}, the last version a person saved. ` : 'No person has saved an earlier version. '}
        {changes === undefined ? 'What it runs could not be compared; read the YAML below.'
          : changes.length === 0 ? 'It runs the same commands and images; the YAML below shows the other changes.'
            : before ? 'It runs differently:' : 'It runs:'}
      </p>
      {changes && changes.length > 0 && (
        <dl className="max-h-80 space-y-2 overflow-y-auto text-xs">
          {changes.map(change => (
            <div key={change.where}>
              <dt className="font-medium">{change.where}</dt>
              {change.before !== undefined && <dd className="whitespace-pre-wrap break-all font-mono text-destructive">- {change.before}</dd>}
              {change.after !== undefined && <dd className={cn('whitespace-pre-wrap break-all font-mono', before && 'text-success')}>{before && '+ '}{change.after}</dd>}
            </div>
          ))}
        </dl>
      )}
    </div>
  )
}

const LINE = { '': '', '+': 'bg-success/15', '-': 'bg-destructive/15' }

/** The whole YAML that would run, marked where an agent changed it. */
export function VersionYaml({ version }: { version: PipelineTemplate }) {
  const { before } = useCompared(version)
  const lines = version.client_id && before ? lineDiff(before.yaml, version.yaml) : lineDiff(version.yaml, version.yaml)
  return (
    <PanelTemplate.Section title={before ? `Pipeline YAML, Compared With v${before.version}` : 'Pipeline YAML'}>
      <pre className="max-h-[32rem] overflow-auto rounded-md border border-border py-2 font-mono text-xs" tabIndex={0} aria-label="Pipeline YAML">
        {lines.map((line, i) => <div key={i} className={cn('w-max min-w-full px-2', LINE[line.change])}>{before && `${line.change || ' '} `}{line.text || ' '}</div>)}
      </pre>
    </PanelTemplate.Section>
  )
}
