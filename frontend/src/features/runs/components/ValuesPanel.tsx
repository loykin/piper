import { PanelTemplate } from '@loykin/designkit'

/** Named values of a run, one per row; nothing without one. */
export function ValuesPanel({ title, values }: { title: string; values: [name: string, value: string, hint?: string][] }) {
  if (values.length === 0) return null
  return (
    <PanelTemplate title={title} className="mb-4 h-auto rounded-lg border border-border">
      <dl className="grid grid-cols-[fit-content(50%)_minmax(0,1fr)] gap-x-3 gap-y-2 wrap-anywhere">
        {values.map(([name, value, hint]) => (
          <PanelTemplate.Row key={name} label={hint ? <span title={hint}>{name}</span> : name} className="col-span-full grid-cols-subgrid">{value}</PanelTemplate.Row>
        ))}
      </dl>
    </PanelTemplate>
  )
}
