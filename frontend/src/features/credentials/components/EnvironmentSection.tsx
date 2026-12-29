import type { ComponentProps } from 'react'
import { DataBodyTemplate } from '@loykin/designkit'
import { emptyEnvVarDraft, type EnvVarDraft } from '@/shared/env'
import { EnvVarEditor } from './EnvVarEditor'

/** The Environment group of a form whose state holds the variables as one list. */
export function EnvironmentSection({ items, errors, onChange }: {
  items: EnvVarDraft[]
  errors: ComponentProps<typeof EnvVarEditor>['errors']
  onChange: (items: EnvVarDraft[]) => void
}) {
  return (
    <DataBodyTemplate.Group layout="stacked" title="Environment">
      <EnvVarEditor
        items={items}
        errors={errors}
        onAdd={() => onChange([...items, emptyEnvVarDraft()])}
        onRemove={rowIndex => onChange(items.filter((_, i) => i !== rowIndex))}
        onUpdate={(rowIndex, patch) => onChange(items.map((item, i) => i === rowIndex ? { ...item, ...patch } : item))}
      />
    </DataBodyTemplate.Group>
  )
}
