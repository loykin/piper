import type { ReactNode } from 'react'
import { FormField } from '@loykin/designkit'
import { ShellMirror } from '@/components/ui/shell-mirror'

/**
 * The field for a command that runs without a shell, with its rules: one
 * argument per line. `note` is what is particular to the caller's command.
 */
export function CommandField({ id, value, onChange, error, note }: {
  id: string
  value: string
  onChange: (value: string) => void
  error?: string
  note?: ReactNode
}) {
  return (
    <FormField
      label="Command"
      htmlFor={id}
      error={error}
      helperText={<>
        One argument per line. To run a shell line, write three lines: <code>sh</code>, <code>-c</code>, then the line itself.
        {note && <> {note}</>}
      </>}
    >
      <ShellMirror value={value} onChange={e => onChange(e.target.value)} placeholder={'python\ntrain.py'} />
    </FormField>
  )
}
