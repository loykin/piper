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
import type { Credential } from '@/features/credentials/types'
import { errorMessage } from '@/lib/format'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'

// ── Storage credentials ─────────────────────────────────────────────────────
// The Member's system credentials that storage.credentialRef can name, always
// of kind s3 and also there before the store is one: the only editable part of
// the Settings page. Rotating or deleting a named credential never swaps the running
// backend; the store reads it again on the Member's next restart. The
// create form is collapsed by default so the section does not read as an
// editable store configuration.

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
  credentials: Credential[]
  /** The one storage.credentialRef names; empty when unset. */
  credentialRef: string
  /** Error from loading the system credentials list, shown with Retry. */
  loadError: unknown
  onRetry: () => void
}

export function StorageCredentialsSection({
  memberId, credentials, credentialRef, loadError, onRetry,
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
      await createSystemCredential.mutateAsync({ name: draft.name.trim(), kind: 's3', data })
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
        title="S3 Credentials"
        description="Access keys for the artifact store of this Member. storage.credentialRef names the one to use, from the next start. Keys are never shown again."
      >
        {loadError ? (
          <QueryErrorNotice message="Failed to load system credentials" error={loadError} onRetry={onRetry} />
        ) : null}
        {credentials.length > 0 && (
          <div className="space-y-1">
            {credentials.map(c => (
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
                  placeholder="s3-artifacts"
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
                noun="S3 Credential"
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
