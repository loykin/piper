import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { useCan } from '@/features/projects/access'
import { RetentionForm } from '@/features/retention/components/RetentionForm'
import { useRetention, useRetentionPreview } from '@/features/retention/hooks'
import { passText, periodText, previewText } from '@/features/retention/periods'
import type { Retention } from '@/features/retention/types'
import { ApiError } from '@/lib/api'
import { fmtDate } from '@/lib/format'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { PageState } from '@/shared/components/PageState'

/** The periods, for who may not change them. */
function RetentionSummary({ retention }: { retention: Retention }) {
  const preview = useRetentionPreview(retention)
  return (
    <>
      <DataBodyTemplate.Field label="Delete Files"><span className="text-sm">{periodText(retention.files_days, retention.installation.files_seconds)}</span></DataBodyTemplate.Field>
      <DataBodyTemplate.Field label="Delete Runs"><span className="text-sm">{periodText(retention.run_days, retention.installation.run_seconds)}</span></DataBodyTemplate.Field>
      {preview.data && <p role="status" className="text-sm">{previewText(preview.data)}</p>}
    </>
  )
}

export default function RetentionPage() {
  const can = useCan()
  const query = useRetention()
  const topBar = <PageTopBar left={<PageCrumbs />} />
  if (query.error instanceof ApiError && query.error.status === 404) {
    return (
      <DataBodyTemplate topBar={topBar} title="Retention">
        <DataBodyTemplate.Group layout="stacked">
          <p className="text-sm text-muted-foreground">The Member that has this project runs an older version of Piper, where a project has no periods of its own.</p>
        </DataBodyTemplate.Group>
      </DataBodyTemplate>
    )
  }
  if (!query.data) return <PageState query={query} noun="retention" topBar={topBar} template="data" />
  const { data: retention } = query
  return (
    <DataBodyTemplate topBar={topBar} title="Retention" description="When the runs of this project are deleted.">
      <DataBodyTemplate.Group layout="stacked" title="Periods"
        description="Never deleted: a run marked Keep, one that a service or a TensorBoard uses, and the newest success of each pipeline.">
        {can('PUT /retention')
          ? <RetentionForm key={`${retention.files_days}/${retention.run_days}`} retention={retention} />
          : <RetentionSummary retention={retention} />}
      </DataBodyTemplate.Group>
      <DataBodyTemplate.Group layout="stacked" title="Last Deletion" description="The last pass that deleted something of this project or failed to.">
        <p className="text-sm">{retention.last_deleted ? `${fmtDate(retention.last_deleted.at)}: ${passText(retention.last_deleted)}` : 'Nothing was deleted yet.'}</p>
      </DataBodyTemplate.Group>
    </DataBodyTemplate>
  )
}
