import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { createCopy } from '@/lib/copy'
import type { Credential } from '../types'
import type { ProjectCredentialKind } from '../kinds'
import { CredentialForm } from './CredentialForm'

/**
 * Creates a credential without leaving the form that needs it (inline
 * create; docs/playbooks/frontend/forms.md). The caller keeps its own state,
 * limits `kinds` to the ones it can use, and selects the new credential in
 * `onCreated`. Render it outside the caller's <form>: React bubbles a
 * portal's submit event to its React parents.
 */
export function CreateCredentialDialog({ open, kinds, description, onCreated, onClose }: {
  open: boolean
  kinds: ProjectCredentialKind[]
  description: string
  onCreated: (credential: Credential) => void
  onClose: () => void
}) {
  return (
    <Dialog open={open} onOpenChange={next => { if (!next) onClose() }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{createCopy('Credential').title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        {open && (
          <CredentialForm
            kinds={kinds}
            onCreated={credential => {
              onCreated(credential)
              onClose()
            }}
            onCancel={onClose}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}
