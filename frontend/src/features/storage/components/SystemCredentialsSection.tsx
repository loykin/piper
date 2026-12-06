import { useState } from 'react'
import { ChevronRight, Plus, Trash2 } from 'lucide-react'
import { zodResolver } from '@hookform/resolvers/zod'
import { useForm } from 'react-hook-form'
import { z } from 'zod'
import { DataBodyTemplate, FormField } from '@loykin/designkit'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { useCreateSystemCredential, useDeleteSystemCredential } from '@/features/credentials/hooks'
import type { Credential, CredentialKind } from '@/features/credentials/types'
import { errorMessage } from '@/lib/format'
import { BACKEND_LABELS, type StorageBackendType } from '@/features/storage/backendUrl'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { MemberScopedBadge } from './ArtifactStoreConfigSection'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'

// ── System Credentials ──────────────────────────────────────────────────────
// The only editable part of this page now that Artifact Store Config above
// is read-only. Named, live-editable credential entries referenced by name
// from the diagnostic view above (via storage.credentialRef) are the same
// safe pattern Airflow's own Connections feature uses — deleting or
// rotating a credential's keys never risks the artifact-unreachable problem
// a live backend swap does. The create form is a secondary, collapsed-by-
// default action so the section itself doesn't read as another editable
// "S3 settings" card sitting next to the read-only one above it.

// New-credential sub-form fields. Only s3 storage resolves a system
// credential (storage.credentialRef), so the form is the s3 key pair.
const EMPTY_DRAFT = { name: '', accessKeyId: '', secretAccessKey: '' }

const credentialDraftSchema = z.object({
  name: z.string().trim().min(1, 'Name is required.'),
  accessKeyId: z.string().trim().min(1, 'access_key_id is required.'),
  secretAccessKey: z.string().trim().min(1, 'secret_access_key is required.'),
})

type CredentialDraft = typeof EMPTY_DRAFT

interface StorageCredentialsSectionProps {
  /** The Member whose system credentials this manages. */
  memberId: string
  backend: StorageBackendType
  activeCredentialKind: CredentialKind
  backendCredentials: Credential[]
  credentialRef: string
  /** Error from loading the system credentials list, shown with Retry. */
  loadError: unknown
  onRetry: () => void
}

export function StorageCredentialsSection({
  memberId, backend, activeCredentialKind, backendCredentials, credentialRef, loadError, onRetry,
}: StorageCredentialsSectionProps) {
  const createSystemCredential = useCreateSystemCredential(memberId)
  const deleteSystemCredential = useDeleteSystemCredential(memberId)
  const [credentialError, setCredentialError] = useState('')
  const [addOpen, setAddOpen] = useState(false)
  const deleteTarget = useDeleteTarget<string>()
  const { register, handleSubmit, reset, formState: { errors } } = useForm<CredentialDraft>({
    resolver: zodResolver(credentialDraftSchema),
    defaultValues: EMPTY_DRAFT,
  })

  async function createCredential(draft: CredentialDraft) {
    setCredentialError('')
    try {
      const data = { access_key_id: draft.accessKeyId.trim(), secret_access_key: draft.secretAccessKey.trim() }
      await createSystemCredential.mutateAsync({ name: draft.name.trim(), kind: activeCredentialKind, data })
      reset(EMPTY_DRAFT)
      setAddOpen(false)
    } catch (err) {
      setCredentialError(errorMessage(err))
    }
  }

  return (
    <>
      <DataBodyTemplate.Group
        layout="stacked"
        title={<>System {BACKEND_LABELS[backend]} Credentials<MemberScopedBadge memberId={memberId} /></>}
        description="Access keys for the artifact store, referenced by name from storage.credentialRef above. Values are write-only."
      >
        {loadError ? (
          <QueryErrorNotice message="Failed to load system credentials" error={loadError} onRetry={onRetry} />
        ) : null}
        {backendCredentials.length > 0 && (
          <div className="space-y-1">
            {backendCredentials.map(c => (
              <div key={c.name} className="flex items-center justify-between rounded-md border border-border px-3 py-2">
                <span className="font-mono text-sm">{c.name}</span>
                <div className="flex items-center gap-2">
                  {credentialRef === c.name && <Badge variant="secondary">in use</Badge>}
                  {c.disabled && <Badge variant="secondary">disabled</Badge>}
                  <IconButton
                    icon={<Trash2 />}
                    label="Delete"
                    onClick={() => deleteTarget.requestDelete(c.name)}
                    className="text-muted-foreground hover:text-destructive"
                  />
                </div>
              </div>
            ))}
          </div>
        )}

        <Collapsible open={addOpen} onOpenChange={setAddOpen} className="group/add-credential">
          <div className="flex justify-end pt-2">
            <CollapsibleTrigger
              render={<Button type="button" variant="outline" size="sm" />}
            >
              <Plus className="mr-1.5 size-3.5" />
              New Credential
              <ChevronRight className="ml-1.5 size-3.5 transition-transform duration-200 group-data-open/add-credential:rotate-90" />
            </CollapsibleTrigger>
          </div>
          <CollapsibleContent>
            <form className="max-w-xl space-y-3 pt-3" noValidate onSubmit={handleSubmit(createCredential)}>
              <FormField label="Name" htmlFor="storage-credential-name" error={errors.name?.message}>
                <Input
                  id="storage-credential-name"
                  placeholder={`${backend}-artifacts`}
                  className="font-mono"
                  aria-invalid={!!errors.name}
                  {...register('name')}
                />
              </FormField>

              <FormField label="access_key_id" htmlFor="storage-credential-accessKeyId" error={errors.accessKeyId?.message}>
                <Input
                  id="storage-credential-accessKeyId"
                  aria-invalid={!!errors.accessKeyId}
                  className="font-mono text-sm"
                  {...register('accessKeyId')}
                />
              </FormField>
              <FormField label="secret_access_key" htmlFor="storage-credential-secretAccessKey" error={errors.secretAccessKey?.message}>
                <Input
                  id="storage-credential-secretAccessKey"
                  type="password"
                  aria-invalid={!!errors.secretAccessKey}
                  className="font-mono text-sm"
                  {...register('secretAccessKey')}
                />
              </FormField>

              <FormSubmitBar
                verb="Add"
                noun={`${BACKEND_LABELS[backend]} Credential`}
                pending={createSystemCredential.isPending}
                error={credentialError}
                onCancel={() => setAddOpen(false)}
              />
            </form>
          </CollapsibleContent>
        </Collapsible>
      </DataBodyTemplate.Group>

      <ConfirmDialog
        open={deleteTarget.open}
        onCancel={deleteTarget.cancel}
        verb="Delete"
        noun="system credential"
        description={<>&quot;{deleteTarget.target}&quot; will be permanently deleted.
{credentialRef === deleteTarget.target && ' It is currently referenced by storage.credentialRef — deleting it will make the artifact store unavailable after the next restart until the storage: block of the server config is updated.'}</>}
        error={deleteTarget.error}
        pending={deleteSystemCredential.isPending}
        onConfirm={() => void deleteTarget.confirm(name => deleteSystemCredential.mutateAsync(name))}
      />
    </>
  )
}
