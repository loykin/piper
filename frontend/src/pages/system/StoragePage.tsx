import { useProjectId } from '@/features/projects/context'
import { useSearchParams } from '@/lib/router'
import { DataBodyTemplate, FormField, PageTopBar } from '@loykin/designkit'
import { SidePanelProvider } from '@loykin/side-panel'
import { useSystemCredentials } from '@/features/credentials/hooks'
import { useMemberChoices } from '@/features/federation/hooks'
import { memberUnavailableReason } from '@/features/federation/members'
import { MemberSelect } from '@/features/federation/components/MemberSelect'
import { useStorageSettings } from '@/features/storage/hooks'
import { BACKEND_CREDENTIAL_KIND, parseStorageURL } from '@/features/storage/backendUrl'
import { ArtifactStoreConfigSection } from '@/features/storage/components/ArtifactStoreConfigSection'
import { StorageCredentialsSection } from '@/features/storage/components/SystemCredentialsSection'
import { UploadsSection } from '@/features/storage/components/UploadsSection'
import { PageCrumbs } from '@/shared/components/PageCrumbs'

// ── route component ─────────────────────────────────────────────────────────
// Owns only the page template, breadcrumb/title, and the state genuinely
// shared across the two Configuration-tab sections: which Member they
// belong to (the ?member= search parameter, defaulting to the Local Member
// when this Home runs one), which backend that Member's storage: block
// configures and which credential it names. The last two are derived
// read-only from the settings query — Artifact Store Config has no
// editable state to own, and System Credentials only reads this to filter
// its list and label the "in use" credential.

const DEFAULT_TAB = 'uploads'

function StoragePageInner() {
  const projectId = useProjectId()
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = searchParams.get('tab') ?? DEFAULT_TAB
  const memberChoices = useMemberChoices()
  const memberId = searchParams.get('member') || memberChoices.defaultMemberId
  // A Member that is not connected answers every call with 503, so its
  // settings are not read until it connects (the directory is polled).
  const memberUnavailable = memberChoices.blockedReason || memberUnavailableReason(memberChoices, memberId)
  const readMemberId = memberChoices.isLoading || memberUnavailable ? '' : memberId

  const settingsQuery = useStorageSettings(readMemberId)
  const storage = settingsQuery.data ?? null

  function handleTabChange(next: string) {
    setSearchParams({ ...Object.fromEntries(searchParams), tab: next }, { replace: true })
  }

  function handleMemberChange(next: string) {
    setSearchParams({ ...Object.fromEntries(searchParams), member: next }, { replace: true })
  }

  const backend = parseStorageURL(storage?.config.url ?? '').backend
  const credentialRef = storage?.config.credentialRef ?? ''

  const systemCredentialsQuery = useSystemCredentials(readMemberId)
  const systemCredentials = systemCredentialsQuery.data ?? []
  const activeCredentialKind = BACKEND_CREDENTIAL_KIND[backend]
  // Keep storage.credentialRef's current credential listed even if it has
  // since been disabled, so a disabled-but-in-use credential doesn't just
  // vanish from this list — the "in use" badge below still needs to find it.
  const backendCredentials = systemCredentials.filter(c => c.kind === activeCredentialKind && (!c.disabled || c.name === credentialRef))

  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs items={['Infrastructure', 'Storage']} />} />}
      title="Storage"
      activeTab={activeTab}
      onTabChange={handleTabChange}
    >
      <DataBodyTemplate.Tab id="uploads" label="Uploads">
        <UploadsSection projectId={projectId} />
      </DataBodyTemplate.Tab>

      <DataBodyTemplate.Tab id="config" label="Configuration">
        <DataBodyTemplate.Group
          layout="stacked"
          title="Member"
          description="Each Member runs its own artifact store and keeps its own system credentials."
        >
          <FormField
            label="Member"
            htmlFor="storage-member"
            error={memberUnavailable || undefined}
            helperText={memberChoices.directoryUnavailable ? 'Federation directory is unavailable; showing the Local Member.' : undefined}
          >
            <MemberSelect id="storage-member" choices={memberChoices} value={memberId} onValueChange={handleMemberChange} />
          </FormField>
        </DataBodyTemplate.Group>

        {readMemberId && <ArtifactStoreConfigSection
          memberId={memberId}
          storage={storage}
          isLoading={settingsQuery.isPending}
          loadError={settingsQuery.error}
          onRetry={() => void settingsQuery.refetch()}
        />}

        {readMemberId && activeCredentialKind && (
          <StorageCredentialsSection
            memberId={memberId}
            backend={backend}
            activeCredentialKind={activeCredentialKind}
            backendCredentials={backendCredentials}
            credentialRef={credentialRef}
            loadError={systemCredentialsQuery.error}
            onRetry={() => void systemCredentialsQuery.refetch()}
          />
        )}
      </DataBodyTemplate.Tab>
    </DataBodyTemplate>
  )
}

export default function StoragePage() {
  return (
    <SidePanelProvider defaultSize={480} defaultMinSize={380} defaultMaxSize={800}>
      <StoragePageInner />
    </SidePanelProvider>
  )
}
