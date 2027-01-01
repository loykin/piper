import { DataBodyTemplate } from '@loykin/designkit'
import StatusBadge from '@/shared/components/StatusBadge'
import type { SettingsSection } from '../types'

/** Draws whatever sections the installation answers; it knows none by name. */
export function SettingsSections({ sections }: { sections: SettingsSection[] }) {
  return sections.map(section => (
    <DataBodyTemplate.Group key={section.title} layout="stacked" title={section.title}
      actions={section.health && <StatusBadge status={section.health.state} />}>
      {section.health?.message && <p role="alert" className="text-sm text-destructive wrap-anywhere">{section.health.message}</p>}
      <dl>
        {section.items.map(item => (
          <div key={item.label} className="grid gap-x-4 gap-y-0.5 border-b border-border py-2 last:border-b-0 md:grid-cols-[18rem_minmax(0,1fr)]">
            <dt className="text-sm text-muted-foreground">{item.label}</dt>
            <dd className="min-w-0 text-sm wrap-anywhere">
              {item.value}
              {item.help && <p className="mt-0.5 text-muted-foreground">{item.help}</p>}
            </dd>
          </div>
        ))}
      </dl>
    </DataBodyTemplate.Group>
  ))
}
