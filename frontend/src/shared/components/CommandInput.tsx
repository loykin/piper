import type { ReactNode } from 'react'
import { ShellMirror } from '@/components/ui/shell-mirror'

/**
 * The input for a command that runs without a shell, with its rules: one
 * argument per line. Every form that asks for such a command uses it; the
 * caller supplies the label and, in `note`, what is particular to its command.
 */
export function CommandInput({ value, onChange, note }: {
  value: string
  onChange: (value: string) => void
  note?: ReactNode
}) {
  return (
    <div className="space-y-1.5">
      <ShellMirror value={value} onChange={e => onChange(e.target.value)} placeholder={'python\ntrain.py'} />
      <p className="text-xs text-muted-foreground">
        One argument per line. To run a shell line, write three lines: <code>sh</code>, <code>-c</code>, then the line itself.
        {note && <> {note}</>}
      </p>
    </div>
  )
}
