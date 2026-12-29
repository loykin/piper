import type { ReactNode } from 'react'
import { FormField } from '@loykin/designkit'
import { ShellMirror } from '@/components/ui/shell-mirror'

interface PrepareFieldProps {
  id: string
  /** One shell command per line. */
  value: string
  onChange: (value: string) => void
  /** Buttons that add lines. */
  children?: ReactNode
}

/** run.prepare of a server that runs over a stored folder. */
export function PrepareField({ id, value, onChange, children }: PrepareFieldProps) {
  return (
    <FormField
      label="Prepare"
      htmlFor={id}
      helperText="One shell command per line, run at every start before Command. The server must answer within 10 minutes, this included."
    >
      {children && <div className="mb-1.5 flex gap-1.5">{children}</div>}
      <ShellMirror value={value} onChange={e => onChange(e.target.value)} minHeight="4rem" />
    </FormField>
  )
}
