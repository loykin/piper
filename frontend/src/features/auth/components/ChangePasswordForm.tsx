import { useState } from 'react'
import { zodResolver } from '@hookform/resolvers/zod'
import { FormField } from '@loykin/designkit'
import { useForm } from 'react-hook-form'
import { z } from 'zod'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { actionLabel } from '@/lib/copy'
import { errorMessage } from '@/lib/format'
import { FormSubmitBar } from '@/shared/components/FormSubmitBar'
import { changePassword } from '../api'
import { useAuth } from '../context'
import { newPassword } from '../password'

const schema = z.object({
  current: z.string().min(1, 'Current password is required.'),
  next: newPassword,
  repeat: z.string(),
}).refine(v => v.next === v.repeat, { path: ['repeat'], message: 'The passwords are not the same.' })

type Values = z.infer<typeof schema>

/**
 * Changes the signed-in user's password. Without `onCancel` there is no way
 * around it: a sign-in card, where the button takes the whole width.
 */
export function ChangePasswordForm({ currentLabel = 'Current Password', onDone, onCancel }: {
  currentLabel?: string
  onDone?: () => void
  onCancel?: () => void
}) {
  const { setUser } = useAuth()
  const [submitError, setSubmitError] = useState('')
  const { register, handleSubmit, formState: { errors, isSubmitting } } = useForm<Values>({
    resolver: zodResolver(schema),
    defaultValues: { current: '', next: '', repeat: '' },
  })

  async function submit(values: Values) {
    setSubmitError('')
    try {
      setUser(await changePassword({ current_password: values.current, new_password: values.next }))
      onDone?.()
    } catch (cause) {
      setSubmitError(errorMessage(cause))
    }
  }

  return (
    <form className="max-w-2xl space-y-3" noValidate onSubmit={handleSubmit(submit)}>
      <FormField label={currentLabel} htmlFor="current-password" error={errors.current?.message}>
        <Input id="current-password" type="password" autoComplete="current-password" aria-invalid={!!errors.current} {...register('current')} />
      </FormField>
      <FormField label="New Password" htmlFor="new-password" error={errors.next?.message}>
        <Input id="new-password" type="password" autoComplete="new-password" aria-invalid={!!errors.next} {...register('next')} />
      </FormField>
      <FormField label="Repeat New Password" htmlFor="repeat-password" error={errors.repeat?.message}>
        <Input id="repeat-password" type="password" autoComplete="new-password" aria-invalid={!!errors.repeat} {...register('repeat')} />
      </FormField>
      {onCancel ? (
        <FormSubmitBar verb="Save" noun="Password" pending={isSubmitting} error={submitError} onCancel={onCancel} />
      ) : (
        <>
          {submitError && <p role="alert" className="text-sm text-destructive">{submitError}</p>}
          <Button type="submit" className="w-full" disabled={isSubmitting}>{actionLabel('Save', 'password', isSubmitting)}</Button>
        </>
      )}
    </form>
  )
}
