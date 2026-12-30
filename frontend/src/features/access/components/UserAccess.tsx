import { useState } from 'react'
import { FormField, PanelTemplate } from '@loykin/designkit'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { useAuth } from '@/features/auth/context'
import { newPassword } from '@/features/auth/password'
import { errorMessage } from '@/lib/format'
import { DialogSubmitFooter } from '@/shared/components/DialogSubmitFooter'
import { useResetPassword, useUpdateUser } from '../hooks'
import type { User } from '../types'

/** An account's admin right, its password, and whether it may sign in. */
export function UserAccess({ user }: { user: User }) {
  const { user: me, capabilities } = useAuth()
  const update = useUpdateUser()
  const [resetting, setResetting] = useState(false)
  if (!capabilities?.user_management) return null
  const own = user.id === me?.id
  return (
    <PanelTemplate.Section title="Access">
      <div className="space-y-4">
        <Toggle
          id="user-system-admin"
          label="System Administrator"
          help="Opens system settings and every project."
          checked={user.system_admin}
          disabled={update.isPending}
          onChange={system_admin => update.mutate({ id: user.id, system_admin })}
        />
        <Toggle
          id="user-enabled"
          label="Can Sign In"
          help="Turning it off signs the user out at once and keeps the account and its projects."
          checked={!user.disabled}
          disabled={update.isPending}
          onChange={enabled => update.mutate({ id: user.id, disabled: !enabled })}
        />
        {update.error && <p role="alert" className="text-sm text-destructive">{errorMessage(update.error)}</p>}
        {!own && <Button size="sm" variant="outline" onClick={() => setResetting(true)}>Reset Password</Button>}
      </div>
      <Dialog open={resetting} onOpenChange={setResetting}>
        <DialogContent className="max-w-md">
          <ResetPasswordBody user={user} onClose={() => setResetting(false)} />
        </DialogContent>
      </Dialog>
    </PanelTemplate.Section>
  )
}

function Toggle({ id, label, help, checked, disabled, onChange }: {
  id: string
  label: string
  help: string
  checked: boolean
  disabled: boolean
  onChange: (checked: boolean) => void
}) {
  return (
    <div className="flex items-center justify-between gap-4">
      <div>
        <Label htmlFor={id}>{label}</Label>
        <p className="text-xs text-muted-foreground">{help}</p>
      </div>
      <Switch id={id} checked={checked} disabled={disabled} onCheckedChange={onChange} />
    </div>
  )
}

function ResetPasswordBody({ user, onClose }: { user: User; onClose: () => void }) {
  const reset = useResetPassword()
  const [password, setPassword] = useState('')
  const [invalid, setInvalid] = useState('')
  function save() {
    if (reset.isPending) return
    const checked = newPassword.safeParse(password)
    setInvalid(checked.success ? '' : checked.error.issues[0].message)
    if (checked.success) reset.mutate({ id: user.id, password }, { onSuccess: onClose })
  }
  return (
    <>
      <DialogHeader>
        <DialogTitle>Reset Password</DialogTitle>
        <DialogDescription>
          {user.username} is signed out everywhere and chooses their own password at the next sign-in.
        </DialogDescription>
      </DialogHeader>
      <form onSubmit={event => { event.preventDefault(); save() }}>
        <FormField
          label="Temporary Password"
          htmlFor="reset-password"
          helperText="Pass it on yourself: Piper does not send it."
          error={invalid || (reset.error ? errorMessage(reset.error) : undefined)}
        >
          <Input id="reset-password" autoComplete="off" spellCheck={false} value={password} onChange={event => setPassword(event.target.value)} />
        </FormField>
      </form>
      <DialogSubmitFooter verb="Save" noun="Password" pending={reset.isPending} onCancel={onClose} onSubmit={save} />
    </>
  )
}
