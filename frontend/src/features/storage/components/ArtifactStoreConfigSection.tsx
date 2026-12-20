import { DataBodyTemplate } from '@loykin/designkit'
import { Badge } from '@/components/ui/badge'
import type { StorageSettingsView } from '@/features/storage/api'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { BACKEND_LABELS, parseStorageURL } from '@/features/storage/backendUrl'

// This settings surface (backend + credentials) belongs to one Member: the
// one chosen in the page's Member selector, whose own storage block and
// system credentials the Home relays. Uploads (the other tab) are
// project-scoped and relay to whichever Member owns the current project,
// so this badge stays on the two Member-scoped groups rather than the
// whole page.
export function MemberScopedBadge({ memberId }: { memberId: string }) {
  if (!memberId) return null
  return (
    <Badge
      variant="outline"
      className="ml-2 align-middle text-xs font-normal"
      title="Configures only this Member's own storage — not the storage of any other Member of this Home."
    >
      {memberId}
    </Badge>
  )
}


// ── Artifact Store Config ───────────────────────────────────────────────────
// Read-only diagnostic: the artifact storage backend (bucket/endpoint/
// region/which-backend) is deploy-time-only configuration, the same class of
// setting as runtime.type or the database driver — see storage_admin.go's
// StorageSettingsView doc comment on the Go side for the full rationale.
// Every notebook-volume template snapshot, viewer, from_artifact/run:latest
// resolution, and past run's artifact download that references the current
// backend would go permanently unreachable the moment a live-edited backend
// took effect, with no warning — so this section only ever shows what's
// actually configured and running, never an editable form. Changing the
// backend requires editing the server config's storage: block and
// restarting the server. This is the "top = what's actually running
// (read-only)" half of the page; System Credentials below is the "bottom =
// manage stored credential entries (editable)" half.

interface ArtifactStoreConfigSectionProps {
  /** The Member whose storage this shows. */
  memberId: string
  storage: StorageSettingsView | null
  isLoading: boolean
  loadError: unknown
  onRetry: () => void
}

export function ArtifactStoreConfigSection({ memberId, storage, isLoading, loadError, onRetry }: ArtifactStoreConfigSectionProps) {
  if (isLoading) {
    return (
      <DataBodyTemplate.Group layout="stacked" title={<>Artifact Store Config<MemberScopedBadge memberId={memberId} /></>}>
        <p className="text-sm text-muted-foreground">Loading…</p>
      </DataBodyTemplate.Group>
    )
  }

  if (loadError) {
    return (
      <DataBodyTemplate.Group layout="stacked" title={<>Artifact Store Config<MemberScopedBadge memberId={memberId} /></>}>
        <QueryErrorNotice message="Failed to load storage configuration" error={loadError} onRetry={onRetry} />
      </DataBodyTemplate.Group>
    )
  }

  const cfg = storage?.config
  const effective = storage?.effective
  const configured = parseStorageURL(cfg?.url ?? '')
  const builtIn = !cfg?.url

  return (
    <DataBodyTemplate.Group
      layout="stacked"
      title={<>Artifact Store Config<MemberScopedBadge memberId={memberId} /></>}
      description="Read-only. Changing the artifact storage backend requires editing the storage: block of this Member's config file and restarting it — the same as the runtime type or the database driver."
    >
      <DataBodyTemplate.Field label="Active Store" description="The store this Member is running with.">
        <div className="space-y-1 text-sm">
          <p><span className="text-muted-foreground">Backend: </span>{effective?.backend || '—'}</p>
          <p className="break-all"><span className="text-muted-foreground">URL: </span><span className="font-mono">{effective?.url || '—'}</span></p>
        </div>
      </DataBodyTemplate.Field>

      <DataBodyTemplate.Field label="Configuration" description="The storage: block of the config this Member started with. Secrets in the URL are shown as ***.">
        <div className="space-y-1 text-sm">
          <p><span className="text-muted-foreground">Backend: </span>{builtIn ? 'File (built-in)' : BACKEND_LABELS[configured.backend]}</p>
          <p className="break-all">
            <span className="text-muted-foreground">storage.url: </span>
            {builtIn ? 'not set (the built-in store under server.data_dir)' : <span className="font-mono">{cfg?.url}</span>}
          </p>
          {!builtIn && configured.backend === 'file' && (
            <p className="break-all"><span className="text-muted-foreground">Path: </span><span className="font-mono">{configured.path || '—'}</span></p>
          )}
          {configured.backend === 's3' && (
            <>
              <p><span className="text-muted-foreground">Bucket: </span>{configured.bucket || '—'}</p>
              <p><span className="text-muted-foreground">Endpoint: </span>{configured.endpoint || '(AWS S3)'}</p>
              <p><span className="text-muted-foreground">Region: </span>{configured.region || '—'}</p>
              <p><span className="text-muted-foreground">Force path style: </span>{configured.forcePathStyle ? 'Yes' : 'No'}</p>
            </>
          )}
          {configured.backend === 'http' && (
            <p><span className="text-muted-foreground">Bearer token: </span>{cfg?.token_set ? 'set' : 'not set'}</p>
          )}
          <p><span className="text-muted-foreground">Credential: </span>{cfg?.credentialRef || 'None'}</p>
        </div>
      </DataBodyTemplate.Field>

    </DataBodyTemplate.Group>
  )
}
