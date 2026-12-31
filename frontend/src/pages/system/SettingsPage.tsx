import type { UseQueryResult } from '@tanstack/react-query'
import { DataBodyTemplate, FormField, PageTopBar } from '@loykin/designkit'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { useSystemCredentials } from '@/features/credentials/hooks'
import { MemberSelect } from '@/features/federation/components/MemberSelect'
import { useMemberChoices } from '@/features/federation/hooks'
import { memberUnavailableReason } from '@/features/federation/members'
import { SettingsSections } from '@/features/settings/components/SettingsSections'
import { StorageCredentialsSection } from '@/features/settings/components/StorageCredentialsSection'
import { useHomeSettings, useMemberSettings } from '@/features/settings/hooks'
import type { SettingsSheet } from '@/features/settings/types'
import { ApiError } from '@/lib/api'
import { useSearchParams } from '@/lib/router'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'

function Loading({ query }: { query: UseQueryResult<SettingsSheet> }) {
  const older = query.error instanceof ApiError && query.error.status === 404
  return (
    <DataBodyTemplate.Group layout="stacked">
      {older ? <p className="text-sm text-muted-foreground">This Member runs an older version of Piper, which does not tell its settings.</p>
        : query.isError ? <QueryErrorNotice message="Failed to load settings" error={query.error} onRetry={() => void query.refetch()} />
          : <p className="text-sm text-muted-foreground">Loading…</p>}
    </DataBodyTemplate.Group>
  )
}

/** The settings of the Member in ?member=, by default the Local Member, and the credentials of its store. */
function MemberSettings() {
  const [searchParams, setSearchParams] = useSearchParams()
  const choices = useMemberChoices()
  const memberId = searchParams.get('member') || choices.defaultMemberId
  // A Member that is not connected answers every call with 503, so it is not
  // read until it connects (the directory is polled).
  const unavailable = choices.blockedReason || memberUnavailableReason(choices, memberId)
  const readMemberId = choices.isLoading || unavailable ? '' : memberId
  const query = useMemberSettings(readMemberId)
  const credentials = useSystemCredentials(readMemberId)
  const used = query.data?.sections.flatMap(section => section.items).find(item => item.key === 'storage.credentialRef' && !item.default)?.value ?? ''

  return (
    <>
      <DataBodyTemplate.Group layout="stacked">
        <FormField label="Member" htmlFor="settings-member" error={unavailable || undefined}
          helperText={choices.directoryUnavailable ? 'Federation directory is unavailable; showing the Local Member.' : undefined}>
          <MemberSelect id="settings-member" choices={choices} value={memberId}
            onValueChange={member => setSearchParams({ ...Object.fromEntries(searchParams), member }, { replace: true })} />
        </FormField>
      </DataBodyTemplate.Group>
      {readMemberId && (query.data ? <SettingsSections sections={query.data.sections} /> : <Loading query={query} />)}
      {readMemberId && (
        <StorageCredentialsSection key={readMemberId} memberId={readMemberId} credentialRef={used}
          credentials={(credentials.data?.items ?? []).filter(c => c.kind === 's3')}
          loadError={credentials.error} onRetry={() => void credentials.refetch()} />
      )}
    </>
  )
}

function HomeSettings() {
  const query = useHomeSettings()
  return query.data ? <SettingsSections sections={query.data.sections} /> : <Loading query={query} />
}

// Each installation tells what it runs with; the Home keeps no copy of a
// Member's. Only the credentials of a store can be changed here.
export default function SettingsPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const tab = searchParams.get('tab') === 'home' ? 'home' : 'members'
  return (
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />} title="Settings"
      description="What the Home and each Member run with. To change a value, set its key in the config file on that host and restart Piper there.">
      <Tabs value={tab} onValueChange={next => setSearchParams({ ...Object.fromEntries(searchParams), tab: String(next) }, { replace: true })}>
        <TabsList>
          <TabsTrigger value="members">Members</TabsTrigger>
          <TabsTrigger value="home">Home</TabsTrigger>
        </TabsList>
        <TabsContent value="members">{tab === 'members' && <MemberSettings />}</TabsContent>
        <TabsContent value="home">{tab === 'home' && <HomeSettings />}</TabsContent>
      </Tabs>
    </DataBodyTemplate>
  )
}
