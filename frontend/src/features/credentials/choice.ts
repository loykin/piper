import type { Choice } from '@/shared/components/ResourcePicker'
import type { Credential } from './types'

/** A credential in a chooser: a disabled one stays the choice of a form that has it, and is no new one. */
export function credentialChoice({ name, disabled, endpoint }: Credential, chosen: string, scope = false): Choice {
  return {
    value: name,
    label: `${name}${disabled ? ' (disabled)' : ''}${scope ? ` · ${endpoint || 'any repo'}` : ''}`,
    disabled: disabled && name !== chosen,
  }
}
