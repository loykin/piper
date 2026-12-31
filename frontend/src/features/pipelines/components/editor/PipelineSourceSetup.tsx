import { zodResolver } from '@hookform/resolvers/zod'
import {
  FormField, Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@loykin/designkit'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { z } from 'zod'
import { Input } from '@/components/ui/input'
import { credentialChoice } from '@/features/credentials/choice'
import { useCredentials } from '@/features/credentials/hooks'
import { useNotebookVolume, useNotebookVolumes } from '@/features/notebooks/hooks'
import type { NotebookVolume } from '@/features/notebooks/types'
import { MAX_ROWS, type ListQuery } from '@/lib/api'
import { autoMatchGitCredential, type SourceKind } from '../../editorModel'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { ResourcePicker } from '@/shared/components/ResourcePicker'

const setupSchema = z.object({
  name: z.string(),
  sourceKind: z.enum(['notebook-volume', 'git', 'none']),
  volumeId: z.string(),
  credential: z.string(),
  repo: z.string(),
  branch: z.string(),
}).superRefine((v, ctx) => {
  if (v.sourceKind === 'notebook-volume' && !v.volumeId) {
    ctx.addIssue({ code: 'custom', path: ['volumeId'], message: 'Select a notebook volume.' })
  } else if (v.sourceKind === 'git' && !v.repo.trim()) {
    ctx.addIssue({ code: 'custom', path: ['repo'], message: 'Repository URL is required.' })
  }
})

const useGitCredentials = (query: ListQuery) => useCredentials({ ...query, kind: 'git' })
const volumeName = (volume: NotebookVolume) => `${volume.label} · ${volume.work_dir}`

export type PipelineSourceSetupValues = z.infer<typeof setupSchema>

/**
 * Locks in the pipeline's single source workspace before the editor opens.
 * `onStart` receives the URL search params the editor reads its source from.
 */
export function PipelineSourceSetup({
  initial, onStart, onCancel,
}: {
  initial: PipelineSourceSetupValues
  onStart: (params: Record<string, string>) => void
  onCancel: () => void
}) {
  const { control, register, handleSubmit, setValue, getValues, formState: { errors } } = useForm<PipelineSourceSetupValues>({
    resolver: zodResolver(setupSchema),
    defaultValues: initial,
  })
  const [sourceKind, credential, repo] = useWatch({ control, name: ['sourceKind', 'credential', 'repo'] })
  const volumeId = useWatch({ control, name: 'volumeId' })
  const volume = useNotebookVolume(volumeId).data

  const credentials = useCredentials({ kind: 'git', limit: MAX_ROWS })
  // With no explicit credential, preview which one the backend will
  // auto-match by endpoint scope so the user knows the source is authenticated.
  const autoMatched = credential ? undefined : autoMatchGitCredential((credentials.data?.items ?? []).filter(c => !c.disabled), repo)

  function submit(v: PipelineSourceSetupValues) {
    const params: Record<string, string> = { source: v.sourceKind, name: v.name.trim() || 'my-pipeline' }
    if (v.sourceKind === 'notebook-volume') params.volume = v.volumeId
    else if (v.sourceKind === 'git') {
      if (v.credential.trim()) params.credential = v.credential.trim()
      params.repo = v.repo.trim()
      if (v.branch.trim()) params.branch = v.branch.trim()
    }
    onStart(params)
  }

  return (
    <form className="space-y-3" noValidate onSubmit={handleSubmit(submit)}>
      <FormField label="Pipeline Name" htmlFor="pipeline-name">
        <Input id="pipeline-name" {...register('name')} />
      </FormField>
      <FormField
        label="Source Type"
        htmlFor="pipeline-source-type"
        helperText={sourceKind === 'none' ? 'Command tasks only — Python and notebook tasks need a volume or repository to run from.' : undefined}
      >
        <Controller
          name="sourceKind"
          control={control}
          render={({ field }) => (
            <Select
              items={[
                { value: 'notebook-volume', label: 'Notebook Volume' },
                { value: 'git', label: 'Git Repository' },
                { value: 'none', label: 'None (commands only)' },
              ]}
              value={field.value}
              onValueChange={v => field.onChange(v as SourceKind)}
            >
              <SelectTrigger id="pipeline-source-type"><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="notebook-volume">Notebook Volume</SelectItem>
                <SelectItem value="git">Git Repository</SelectItem>
                <SelectItem value="none">None (commands only)</SelectItem>
              </SelectContent>
            </Select>
          )}
        />
      </FormField>
      {sourceKind === 'notebook-volume' ? (
        <FormField label="Notebook Volume" htmlFor="pipeline-volume" error={errors.volumeId?.message}>
          <Controller
            name="volumeId"
            control={control}
            render={({ field }) => (
              <ResourcePicker
                id="pipeline-volume"
                noun="notebook volumes"
                useRows={useNotebookVolumes}
                choice={row => ({ value: row.id, label: volumeName(row) })}
                value={field.value}
                label={volume && volumeName(volume)}
                onChange={field.onChange}
                placeholder="— select a volume —"
                aria-invalid={!!errors.volumeId}
              />
            )}
          />
        </FormField>
      ) : sourceKind === 'git' ? (
        <div className="space-y-3">
          <FormField
            label={<>Git Credential <span className="font-normal text-muted-foreground/70">(optional)</span></>}
            htmlFor="pipeline-git-credential"
            helperText={
              credential
                ? 'Using the selected credential.'
                : autoMatched
                  ? `Auto-matched: ${autoMatched.name} · ${autoMatched.endpoint}`
                  : 'Leave empty to auto-match a registered credential, or clone unauthenticated.'
            }
          >
            <Controller
              name="credential"
              control={control}
              render={({ field }) => (
                <ResourcePicker
                  id="pipeline-git-credential"
                  noun="git credentials"
                  useRows={useGitCredentials}
                  choice={row => credentialChoice(row, initial.credential, true)}
                  fixed={[{ value: '', label: 'Auto-match by repository URL' }]}
                  value={field.value}
                  onChange={(name, row) => {
                    field.onChange(name)
                    if (row?.endpoint && !getValues('repo').trim()) setValue('repo', row.endpoint)
                  }}
                />
              )}
            />
          </FormField>
          <FormField label="Repository URL" htmlFor="pipeline-git-repo" error={errors.repo?.message}>
            <Input id="pipeline-git-repo" placeholder="https://github.com/org/repo.git" aria-invalid={!!errors.repo} {...register('repo')} />
          </FormField>
          <FormField label="Branch" htmlFor="pipeline-git-branch">
            <Input id="pipeline-git-branch" placeholder="main" {...register('branch')} />
          </FormField>
        </div>
      ) : null}
      <FormSubmitBar verb="Start" noun="Editing" pending={false} onCancel={onCancel} />
    </form>
  )
}
