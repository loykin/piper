import { useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import {
  DataBodyTemplate,
  FormField,
  Input,
  Label,
  PageTopBar,
  Switch,
} from '@loykin/designkit'
import { Controller, useForm } from 'react-hook-form'
import { z } from 'zod'
import { useCreateUser } from '@/features/access/hooks'
import { newPassword } from '@/features/auth/password'
import { useNavigate } from '@/lib/router'
import { errorMessage } from '@/lib/format'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { createCopy } from '@/lib/copy'

const createUserSchema = z.object({
  username: z.string().trim().min(1, 'Username is required.').max(128, 'Username must be at most 128 characters.').regex(/^\S+$/, 'Username must not contain spaces.'),
  password: newPassword,
  systemAdmin: z.boolean(),
})

type CreateUserValues = z.infer<typeof createUserSchema>

export default function UserCreatePage() {
  const navigate = useNavigate()
  const createUser = useCreateUser()
  const [submitError, setSubmitError] = useState('')
  const {
    control,
    register,
    handleSubmit,
    formState: { errors },
  } = useForm<CreateUserValues>({
    resolver: zodResolver(createUserSchema),
    defaultValues: { username: '', password: '', systemAdmin: false },
  })

  async function submit(values: CreateUserValues) {
    setSubmitError('')
    try {
      await createUser.mutateAsync({
        username: values.username,
        password: values.password,
        system_admin: values.systemAdmin,
      })
      void navigate('/users')
    } catch (cause) {
      setSubmitError(errorMessage(cause))
    }
  }

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={[createCopy('User').crumb]} />} />}
      title={createCopy('User').title}
      description="Create a local Piper account. Usernames are login identifiers and do not need to be email addresses."
    >
      <DataBodyTemplate.Group
        layout="stacked"
        title="Account"
        description="Set the login credentials and system-wide access."
      >
        <form
          id="create-user-form"
          className="space-y-3"
          noValidate
          onSubmit={handleSubmit(submit)}
        >
          <FormField label="Username" htmlFor="create-user-username" error={errors.username?.message}>
            <Input
              id="create-user-username"
              autoComplete="username"
              placeholder="ml-admin"
              className="h-8 text-sm"
              aria-invalid={!!errors.username}
              {...register('username')}
            />
          </FormField>

          <FormField label="Temporary Password" htmlFor="create-user-password" error={errors.password?.message} helperText="Pass it on yourself. They choose their own at the first sign-in.">
            <Input
              id="create-user-password"
              autoComplete="off"
              spellCheck={false}
              className="h-8 text-sm"
              aria-invalid={!!errors.password}
              {...register('password')}
            />
          </FormField>

          <Controller
            name="systemAdmin"
            control={control}
            render={({ field }) => (
              <div className="flex items-center justify-between">
                <div>
                  <Label htmlFor="create-user-admin">System Administrator</Label>
                  <p className="text-sm text-muted-foreground">
                    Grants access to system-wide settings and all projects.
                  </p>
                </div>
                <Switch
                  id="create-user-admin"
                  checked={field.value}
                  onCheckedChange={field.onChange}
                />
              </div>
            )}
          />

          <FormSubmitBar
            verb="Create"
            noun="User"
            pending={createUser.isPending}
            error={submitError}
            onCancel={() => void navigate('/users')}
          />
        </form>
      </DataBodyTemplate.Group>
    </DataBodyTemplate>
  )
}
