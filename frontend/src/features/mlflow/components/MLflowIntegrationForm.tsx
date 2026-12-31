import { zodResolver } from '@hookform/resolvers/zod'
import { Controller, useForm } from 'react-hook-form'
import { z } from 'zod'
import { DataBodyTemplate, FormField } from '@loykin/designkit'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { credentialChoice } from '@/features/credentials/choice'
import { useCredentials } from '@/features/credentials/hooks'
import type { ListQuery } from '@/lib/api'
import { ResourcePicker } from '@/shared/components/ResourcePicker'
import type { MLflowIntegration, MLflowIntegrationRequest } from '../types'
import { MLflowExportOffNotice } from './MLflowExportOffNotice'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'

const schema = z.object({
  name: z.string().trim().min(1, 'Name is required.'),
  tracking_uri: z.string().trim().url('Enter a valid Tracking Server URL.'),
  credential_ref: z.string(),
  experiment_template: z.string().trim().min(1, 'Experiment template is required.'),
  enabled: z.boolean(),
  default: z.boolean(),
  export_pipelines: z.boolean(),
})
type Values = z.infer<typeof schema>

const useMLflowCredentials = (query: ListQuery) => useCredentials({ ...query, kind: 'mlflow' })

export function MLflowIntegrationForm({ initial, busy, error, onSubmit, onCancel }: { initial?: MLflowIntegration; busy: boolean; error?: string; onSubmit: (value: MLflowIntegrationRequest) => Promise<void>; onCancel: () => void }) {
  const { control, register, handleSubmit, formState: { errors } } = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: {
      name: initial?.name ?? '', tracking_uri: initial?.tracking_uri ?? '', credential_ref: initial?.credential_ref ?? '',
      experiment_template: initial?.experiment_template || 'piper/{project_id}/{experiment_or_pipeline}',
      enabled: initial?.enabled ?? true, default: initial?.default ?? true,
      export_pipelines: initial?.export_pipelines ?? true,
    },
  })
  return <form className="space-y-4" noValidate onSubmit={handleSubmit(value => onSubmit({ ...value, artifact_mode: 'reference' }))}>
    <MLflowExportOffNotice />
    <FormField label="Name" htmlFor="mlflow-name" error={errors.name?.message}><Input id="mlflow-name" {...register('name')} placeholder="production-mlflow" /></FormField>
    <FormField label="Tracking URI" htmlFor="mlflow-uri" error={errors.tracking_uri?.message} helperText="HTTPS is required unless the server config sets outbound.allow_http. A private or local address must be trusted in the server's outbound config."><Input id="mlflow-uri" className="font-mono" {...register('tracking_uri')} placeholder="https://mlflow.example.com" /></FormField>
    <FormField label="Credential" htmlFor="mlflow-credential" error={errors.credential_ref?.message} helperText="Credential values stay write-only; only this reference is stored here.">
      <Controller name="credential_ref" control={control} render={({ field }) => (
        <ResourcePicker
          id="mlflow-credential"
          noun="credentials"
          useRows={useMLflowCredentials}
          choice={credential => credentialChoice(credential, initial?.credential_ref ?? '')}
          fixed={[{ value: '', label: 'None (server without login)' }]}
          value={field.value}
          onChange={field.onChange}
          className="w-72"
        />
      )} />
    </FormField>
    <FormField label="Experiment Template" htmlFor="mlflow-template" error={errors.experiment_template?.message}><Input id="mlflow-template" className="font-mono" {...register('experiment_template')} /></FormField>
    <DataBodyTemplate.Group layout="stacked" title="Export Scope" description="Artifacts remain authoritative in Piper; MLflow receives references.">
      {([['enabled', 'Enable integration'], ['default', 'Use as project default'], ['export_pipelines', 'Export pipeline runs']] as const).map(([name, label]) => <Controller key={name} name={name} control={control} render={({ field }) => <div className="flex items-center justify-between rounded-md border border-border p-3"><span className="text-sm">{label}</span><Switch checked={field.value} onCheckedChange={field.onChange} aria-label={label} /></div>} />)}
    </DataBodyTemplate.Group>
    {initial
      ? <FormSubmitBar verb="Save" noun="Changes" pending={busy} error={error} onCancel={onCancel} />
      : <FormSubmitBar verb="Create" noun="MLflow Integration" pending={busy} error={error} onCancel={onCancel} />}
  </form>
}
