import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { useNavigate } from '@/lib/router'
import { useProjectId } from '@/features/projects/context'
import { CredentialForm } from '@/features/credentials/components/CredentialForm'
import { PROJECT_CREDENTIAL_KINDS } from '@/features/credentials/kinds'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { createCopy } from '@/lib/copy'

export default function CredentialCreatePage() {
  const projectId = useProjectId()
  const navigate = useNavigate()
  const listPath = `/projects/${projectId}/credentials`

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={['Infrastructure', { label: 'Credentials', to: listPath }, createCopy('Credential').crumb]} />} />}
      title={createCopy('Credential').title}
      description="Create a write-only credential. Stored values are never returned by the API."
    >
      <DataBodyTemplate.Group
        layout="stacked"
        title="Credential"
        description="Stored values are write-only — the API never returns them again."
      >
        <CredentialForm
          kinds={PROJECT_CREDENTIAL_KINDS}
          onCreated={() => void navigate(listPath)}
          onCancel={() => void navigate(listPath)}
        />
      </DataBodyTemplate.Group>
    </DataBodyTemplate>
  )
}
