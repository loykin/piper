import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { useCan } from '@/features/projects/access'
import { RetentionForm } from '@/features/retention/components/RetentionForm'
import { useRetention, useRetentionPreview } from '@/features/retention/hooks'
import { periodText, previewText } from '@/features/retention/periods'
import type { Retention } from '@/features/retention/types'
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
    </DataBodyTemplate>
  )
}
