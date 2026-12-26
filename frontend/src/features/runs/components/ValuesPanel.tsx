import { PanelTemplate } from '@loykin/designkit'

/** Named values of a run, one per row; nothing without one. */
export function ValuesPanel({ title, values }: { title: string; values: [name: string, value: string][] }) {
  if (values.length === 0) return null
  return (
    <PanelTemplate title={title} className="mb-4 h-auto rounded-lg border border-border">
      <dl className="space-y-2">
        {values.map(([name, value]) => (
          <PanelTemplate.Row key={name} label={name}>{value}</PanelTemplate.Row>
        ))}
      </dl>
    </PanelTemplate>
  )
}
