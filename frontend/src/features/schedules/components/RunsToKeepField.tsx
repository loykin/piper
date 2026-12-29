import type { ComponentProps } from 'react'
import { FormField } from '@loykin/designkit'
import { Input } from '@/components/ui/input'

interface RunsToKeepFieldProps extends ComponentProps<typeof Input> {
  id: string
  error?: string
}

/** How many finished runs a cron schedule keeps (`max_runs`). */
export function RunsToKeepField({ id, error, ...input }: RunsToKeepFieldProps) {
  return (
    <FormField
      label="Runs to Keep"
      htmlFor={id}
      error={error}
      helperText="Older finished runs are deleted with their files. Leave blank to keep all."
    >
      <Input id={id} type="number" min={0} step={1} placeholder="All" className="h-8 text-sm" aria-invalid={!!error} {...input} />
    </FormField>
  )
}
