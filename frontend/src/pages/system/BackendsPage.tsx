import { Badge } from '@/components/ui/badge'
import { DataBodyTemplate, FormField, PageTopBar } from '@loykin/designkit'
import { useSearchParams } from '@/lib/router'
import { fmtBytes } from '@/lib/format'
import { useMemberBackends } from '@/features/backends/hooks'
import { ARTIFACT_STORE_LABELS, BACKEND_CREDENTIAL_KIND, statsBackendLabel } from '@/features/backends/labels'
import { BackendSection } from '@/features/backends/components/BackendSection'
import { StorageCredentialsSection } from '@/features/backends/components/StorageCredentialsSection'
import { useSystemCredentials } from '@/features/credentials/hooks'
import { useMemberChoices } from '@/features/federation/hooks'
import { memberUnavailableReason } from '@/features/federation/members'
import { MemberSelect } from '@/features/federation/components/MemberSelect'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { PageCrumbs } from '@/shared/components/PageCrumbs'

// One Member's backends (the ?member= search parameter, defaulting to the
// Local Member when this Home runs one): its artifact store with the system
// credentials that store resolves, and its statistics backends. All of it is
// read-only except the credentials: the backends are the Member's storage:
// and stats: config blocks, applied on restart.
export default function BackendsPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const memberChoices = useMemberChoices()
  const memberId = searchParams.get('member') || memberChoices.defaultMemberId
  // A Member that is not connected answers every call with 503, so it is
  // not read until it connects (the directory is polled).
  const memberUnavailable = memberChoices.blockedReason || memberUnavailableReason(memberChoices, memberId)
  const readMemberId = memberChoices.isLoading || memberUnavailable ? '' : memberId

  const backendsQuery = useMemberBackends(readMemberId)
  const backends = backendsQuery.data
  const store = backends?.artifact_store
  const stats = backends?.stats

  const credentialsQuery = useSystemCredentials(readMemberId)
  const credentialKind = store ? BACKEND_CREDENTIAL_KIND[store.backend] : undefined
  const credentialRef = store?.credential_ref ?? ''
  // Keep the credential storage.credentialRef names listed even when it is
  // disabled, so its "in use" badge does not vanish.
  const storeCredentials = (credentialsQuery.data ?? [])
    .filter(c => c.kind === credentialKind && (!c.disabled || c.name === credentialRef))

  function handleMemberChange(next: string) {
    setSearchParams({ ...Object.fromEntries(searchParams), member: next }, { replace: true })
  }

  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Backends"
      description="Each Member runs its own artifact store and statistics backends. They are set in the Member's config file (storage: and stats:) and applied on restart."
    >
      <DataBodyTemplate.Group layout="stacked" title="Member">
        <FormField
          label="Member"
          htmlFor="backends-member"
          error={memberUnavailable || undefined}
          helperText={memberChoices.directoryUnavailable ? 'Federation directory is unavailable; showing the Local Member.' : undefined}
        >
          <MemberSelect id="backends-member" choices={memberChoices} value={memberId} onValueChange={handleMemberChange} />
        </FormField>
      </DataBodyTemplate.Group>

      {/* Stands in for the Artifact Store and Statistics sections until they load. */}
      {readMemberId && !backends && (
        <DataBodyTemplate.Group layout="stacked" title="Artifact Store and Statistics">
          {backendsQuery.isError
            ? <QueryErrorNotice message="Failed to load backends" error={backendsQuery.error} onRetry={() => void backendsQuery.refetch()} />
            : <p className="text-sm text-muted-foreground">Loading…</p>}
        </DataBodyTemplate.Group>
      )}

      {readMemberId && store && stats && (
        <>
          <BackendSection title="Artifact Store" memberId={memberId} health={store.health}
            description="Run artifacts, template snapshots and uploads. Secrets in the URL are shown as ***."
          >
            <DataBodyTemplate.Field label="Backend">
              <span className="text-sm">{store.built_in ? 'File (built-in)' : ARTIFACT_STORE_LABELS[store.backend]}</span>
            </DataBodyTemplate.Field>
            <DataBodyTemplate.Field label="URL">
              <span className="break-all font-mono text-sm">{store.url}</span>
            </DataBodyTemplate.Field>
            {store.credential_ref && (
              <DataBodyTemplate.Field label="Credential">
                <span className="font-mono text-sm">{store.credential_ref}</span>
              </DataBodyTemplate.Field>
            )}
            {!store.built_in && (store.backend === 'http' || store.backend === 'https') && (
              <DataBodyTemplate.Field label="Bearer Token">
                <span className="text-sm">{store.token_set ? 'Set' : 'Not set'}</span>
              </DataBodyTemplate.Field>
            )}
          </BackendSection>

          {credentialKind && (
            <StorageCredentialsSection
              memberId={memberId}
              backend={store.backend}
              activeCredentialKind={credentialKind}
              backendCredentials={storeCredentials}
              credentialRef={credentialRef}
              loadError={credentialsQuery.error}
              onRetry={() => void credentialsQuery.refetch()}
            />
          )}

          <BackendSection title="Statistics" memberId={memberId} health={stats.health}
            description="Run logs and metrics. While the backend is degraded, writes queue on this Member and are delivered when it recovers."
          >
            <DataBodyTemplate.Field label="Logs Backend">
              <span className="text-sm">{statsBackendLabel(stats.logs_backend)}</span>
            </DataBodyTemplate.Field>
            <DataBodyTemplate.Field label="Metrics Backend">
              <span className="text-sm">{statsBackendLabel(stats.metrics_backend)}</span>
            </DataBodyTemplate.Field>
            <DataBodyTemplate.Field label="Queued">
              <span className="text-sm">{fmtBytes(stats.pending_bytes)}</span>
            </DataBodyTemplate.Field>
            <DataBodyTemplate.Field label="Query Capabilities">
              <div className="flex flex-wrap gap-1.5">
                <Badge variant={stats.full_text_search ? 'default' : 'outline'}>Full-text search</Badge>
                <Badge variant={stats.time_range ? 'default' : 'outline'}>Time range</Badge>
                <Badge variant={stats.metric_key_filter ? 'default' : 'outline'}>Metric key filter</Badge>
              </div>
            </DataBodyTemplate.Field>
          </BackendSection>
        </>
      )}
    </DataBodyTemplate>
  )
}
