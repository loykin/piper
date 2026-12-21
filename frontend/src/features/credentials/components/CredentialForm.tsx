import { useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import { FormField, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { z } from 'zod'
import { Input } from '@/components/ui/input'
import { errorMessage } from '@/lib/format'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { useCreateCredential } from '../hooks'
import { secretEntriesPayload, secretEntrySchema, type SecretEntry } from '../secretEntries'
import type { Credential } from '../types'
import type { ProjectCredentialKind } from '../kinds'
import { SecretEntriesField } from './SecretEntriesField'

const KIND_LABEL: Record<ProjectCredentialKind, string> = {
  generic: 'Generic',
  git: 'Git',
  slack: 'Slack',
  webhook: 'Webhook',
  mlflow: 'MLflow',
}

// The keys each kind expects, prefilled so the user only types values.
const KIND_FIELDS: Record<ProjectCredentialKind, string[]> = {
  generic: [''],
  git: ['username', 'token'],
  slack: ['webhook_url'],
  webhook: ['url', 'header_Authorization'],
  mlflow: ['token'],
}

function fieldsForKind(kind: ProjectCredentialKind): SecretEntry[] {
  return KIND_FIELDS[kind].map(key => ({ key, value: '' }))
}

const credentialSchema = z.object({
  name: z.string().trim().min(1, 'Name is required.'),
  kind: z.enum(['generic', 'git', 'slack', 'webhook', 'mlflow']),
  endpoint: z.string(),
  entries: z.array(secretEntrySchema),
}).superRefine((values, ctx) => {
  if (Object.keys(secretEntriesPayload(values.kind, values.entries)).length === 0) {
    ctx.addIssue({
      code: 'custom',
      path: ['entries'],
      message: values.kind === 'generic' ? 'Enter at least one key.' : 'Enter at least one key with a value.',
    })
  }
})

type CredentialValues = z.infer<typeof credentialSchema>

/**
 * The one project credential create form. The Credentials create page
 * renders it with every project kind; a form that needs a credential of its
 * own (an alert rule's channel) renders it in `CreateCredentialDialog` with
 * the kinds it can use. `kinds[0]` is the preselected kind.
 */
export function CredentialForm({ kinds, onCreated, onCancel }: {
  kinds: ProjectCredentialKind[]
  onCreated: (credential: Credential) => void
  onCancel: () => void
}) {
  const createCredential = useCreateCredential()
  const [submitError, setSubmitError] = useState('')
  const { control, register, handleSubmit, reset, getValues, formState: { errors } } = useForm<CredentialValues>({
    resolver: zodResolver(credentialSchema),
    defaultValues: { name: '', kind: kinds[0], endpoint: '', entries: fieldsForKind(kinds[0]) },
  })
  const kind = useWatch({ control, name: 'kind' })

  function handleKindChange(next: ProjectCredentialKind) {
    // Each kind has its own expected keys; keep only the name typed so far.
    reset({ name: getValues('name'), kind: next, endpoint: '', entries: fieldsForKind(next) })
  }

  async function submit(values: CredentialValues) {
    setSubmitError('')
    try {
      const credential = await createCredential.mutateAsync({
        name: values.name.trim(),
        kind: values.kind,
        endpoint: values.kind === 'git' ? values.endpoint.trim() : undefined,
        data: secretEntriesPayload(values.kind, values.entries),
      })
      onCreated(credential)
    } catch (cause) {
      setSubmitError(errorMessage(cause))
    }
  }

  const entriesError = errors.entries?.root?.message ?? errors.entries?.message

  return (
    <form className="space-y-3" noValidate onSubmit={handleSubmit(submit)}>
      <FormField label="Name" htmlFor="credential-name" error={errors.name?.message}>
        <Input
          id="credential-name"
          placeholder={kind === 'git' ? 'github-acme' : kind === 'slack' || kind === 'webhook' ? 'team-alerts' : 'wandb'}
          className="h-8 font-mono text-sm"
          aria-invalid={!!errors.name}
          {...register('name')}
        />
      </FormField>

      <FormField label="Kind" htmlFor="credential-kind">
        <Controller
          name="kind"
          control={control}
          render={({ field }) => (
            <Select
              items={kinds.map(value => ({ value, label: KIND_LABEL[value] }))}
              value={field.value}
              onValueChange={value => handleKindChange((value ?? kinds[0]) as ProjectCredentialKind)}
            >
              <SelectTrigger id="credential-kind" className="h-8 w-44 text-sm">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {kinds.map(value => <SelectItem key={value} value={value}>{KIND_LABEL[value]}</SelectItem>)}
              </SelectContent>
            </Select>
          )}
        />
      </FormField>

      {kind === 'git' && (
        <FormField
          label={<>Endpoint URL prefix <span className="ml-1 text-xs text-muted-foreground">(optional)</span></>}
          htmlFor="credential-endpoint"
        >
          <Input
            id="credential-endpoint"
            placeholder="https://github.com/myorg/"
            className="h-8 font-mono text-sm"
            {...register('endpoint')}
          />
        </FormField>
      )}

      <SecretEntriesField
        control={control}
        register={register}
        label={kind === 'generic' ? 'Data' : kind === 'git' || kind === 'mlflow' ? 'Credentials' : 'Notification endpoint'}
        keyPlaceholder={kind === 'git' || kind === 'mlflow' ? 'token' : kind === 'slack' ? 'webhook_url' : kind === 'webhook' ? 'url' : 'api_key'}
        error={entriesError}
      />

      <FormSubmitBar
        verb="Create"
        noun="Credential"
        pending={createCredential.isPending}
        error={submitError}
        onCancel={onCancel}
      />
    </form>
  )
}
