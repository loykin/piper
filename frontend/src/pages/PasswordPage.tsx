import { useState } from 'react'
import { DataBodyTemplate, LoginBodyTemplate, PageTopBar } from '@loykin/designkit'
import { Button } from '@/components/ui/button'
import { ChangePasswordForm } from '@/features/auth/components/ChangePasswordForm'
import { useAuth } from '@/features/auth/context'
import { useNavigate } from '@/lib/router'
import { PageCrumbs } from '@/shared/components/PageCrumbs'

/** Changing one's own password, from the account menu. */
export default function PasswordPage() {
  const navigate = useNavigate()
  const [done, setDone] = useState(false)
  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={['Change Password']} />} />}
      title="Change Password"
      description="Changing it signs you out everywhere else."
    >
      <DataBodyTemplate.Group layout="stacked" title="Password" description="At least 8 characters.">
        {done
          ? <p role="status" className="text-sm">Your password is changed.</p>
          : <ChangePasswordForm onDone={() => setDone(true)} onCancel={() => void navigate('/')} />}
      </DataBodyTemplate.Group>
    </DataBodyTemplate>
  )
}

/**
 * All a user sees while somebody else knows their password (a new account,
 * or one an admin reset): the server refuses every other request.
 */
export function ForcedPasswordPage() {
  const { user, logout } = useAuth()
  return (
    <LoginBodyTemplate layout="centered" card="card" cardWidth="sm">
      <div className="space-y-6">
        <div className="space-y-1 text-center">
          <h1 className="text-xl font-semibold">Choose Your Password</h1>
          <p className="text-sm text-muted-foreground">
            An admin set the password of {user?.username}. Choose your own to continue.
          </p>
        </div>
        <ChangePasswordForm currentLabel="Temporary Password" />
        <Button variant="link" className="w-full" onClick={() => void logout()}>Sign Out</Button>
      </div>
    </LoginBodyTemplate>
  )
}
