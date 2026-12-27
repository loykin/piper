import { useEffect, useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import {
  Checkbox,
  DataBodyTemplate,
  FormField,
  Input,
  PageTopBar,
} from '@loykin/designkit'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { z } from 'zod'
import { useMemberChoices } from '@/features/federation/hooks'
import { memberUnavailableReason } from '@/features/federation/members'
import { MemberSelect } from '@/features/federation/components/MemberSelect'
import { addExamplePipeline } from '@/features/pipelines/example'
import { useCreateProject } from '@/features/projects/hooks'
import { Label } from '@/components/ui/label'
import { useNavigate } from '@/lib/router'
import { errorMessage } from '@/lib/format'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { createCopy } from '@/lib/copy'

const projectSchema = z.object({
  id: z.string().trim().min(1, 'Project ID is required.').regex(/^[a-z0-9][a-z0-9-]{0,62}$/, 'Use lowercase letters, numbers, and hyphens only.'),
  name: z.string().trim().min(1, 'Project name is required.'),
  description: z.string().trim(),
  ownerMemberID: z.string().trim().min(1, 'Owner Member is required.'),
})

type ProjectValues = z.infer<typeof projectSchema>

export default function ProjectCreatePage() {
  const navigate = useNavigate()
  const createProject = useCreateProject()
  const memberChoices = useMemberChoices()
  const [submitError, setSubmitError] = useState('')
  const [withExample, setWithExample] = useState(true)
  const {
    control,
    register,
    handleSubmit,
    getValues,
    setValue,
    formState: { errors },
  } = useForm<ProjectValues>({
    resolver: zodResolver(projectSchema),
    defaultValues: { id: '', name: '', description: '', ownerMemberID: '' },
  })

  // The Local Member when this Home runs one, otherwise the only connected
  // Member is preselected; it never replaces a choice (the directory is
  // polled). Only a connected Member can own a new project:
  // the create calls the owner, which answers 503 when it is not connected.
  const { defaultMemberId } = memberChoices
  useEffect(() => {
    if (defaultMemberId && !getValues('ownerMemberID')) setValue('ownerMemberID', defaultMemberId)
  }, [defaultMemberId, getValues, setValue])
  const ownerMemberID = useWatch({ control, name: 'ownerMemberID' })
  const ownerUnavailable = memberChoices.blockedReason || memberUnavailableReason(memberChoices, ownerMemberID)

  async function submit(values: ProjectValues) {
    setSubmitError('')
    try {
      const project = await createProject.mutateAsync({
        id: values.id,
        name: values.name,
        description: values.description,
        owner_member_id: values.ownerMemberID,
      })
      // The project stands without its example: the Templates page, where a
      // project opens, offers it again when adding it failed.
      if (withExample) await addExamplePipeline(project.id).catch(() => undefined)
      void navigate(`/projects/${project.id}`, { replace: true })
    } catch (cause) {
      setSubmitError(errorMessage(cause))
    }
  }

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={['Projects', createCopy('Project').crumb]} />} />}
      title={createCopy('Project').title}
      description="Create the Home directory entry and choose the Member that owns its execution state."
    >
      <DataBodyTemplate.Group
        layout="stacked"
        title="Project Directory"
        description="The Owner Member stores and executes this project's pipelines, runs, schedules, notebooks, and services."
      >
        <form className="space-y-3" noValidate onSubmit={handleSubmit(submit)}>
          <FormField label="Project ID" htmlFor="project-id" error={errors.id?.message}>
            <Input id="project-id" placeholder="my-project" className="h-8 text-sm" aria-invalid={!!errors.id} {...register('id')} />
          </FormField>
          <FormField label="Name" htmlFor="project-name" error={errors.name?.message}>
            <Input id="project-name" placeholder="My Project" className="h-8 text-sm" aria-invalid={!!errors.name} {...register('name')} />
          </FormField>
          <FormField label="Description" htmlFor="project-description">
            <Input id="project-description" className="h-8 text-sm" {...register('description')} />
          </FormField>
          <FormField
            label="Owner Member"
            htmlFor="project-owner-member"
            error={errors.ownerMemberID?.message || ownerUnavailable || undefined}
            helperText={memberChoices.directoryUnavailable ? 'Federation directory is unavailable; Local Member will be used.' : undefined}
          >
            <Controller
              name="ownerMemberID"
              control={control}
              render={({ field }) => (
                <MemberSelect
                  id="project-owner-member"
                  choices={memberChoices}
                  value={field.value}
                  onValueChange={field.onChange}
                  invalid={!!errors.ownerMemberID}
                />
              )}
            />
          </FormField>
          <Label className="flex items-center gap-2 text-sm font-normal">
            <Checkbox checked={withExample} onCheckedChange={checked => setWithExample(checked === true)} />
            Add an Example Pipeline
          </Label>
          <FormSubmitBar
            verb="Create"
            noun="Project"
            pending={createProject.isPending}
            disabled={!!ownerUnavailable}
            error={submitError}
            onCancel={() => void navigate(-1)}
          />
        </form>
      </DataBodyTemplate.Group>
    </DataBodyTemplate>
  )
}
