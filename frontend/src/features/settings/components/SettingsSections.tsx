import { useState } from 'react'
import { DataBodyTemplate } from '@loykin/designkit'
import { Switch } from '@/components/ui/switch'
import StatusBadge from '@/shared/components/StatusBadge'
import type { SettingsItem, SettingsSection } from '../types'

const isPlainDefault = (item: SettingsItem) => Boolean(item.key) && item.default && !item.always

function ItemRow({ item }: { item: SettingsItem }) {
  return (
    <div className="grid gap-x-4 gap-y-0.5 border-b border-border py-2 last:border-b-0 md:grid-cols-[18rem_minmax(0,1fr)]">
      <dt className="text-sm text-muted-foreground"><span title={item.key}>{item.label}</span></dt>
      <dd className="min-w-0 text-sm wrap-anywhere">
        {item.value}
        {item.key && item.default && <span className="ml-2 text-xs text-muted-foreground">default</span>}
      </dd>
    </div>
  )
}

/**
 * Draws whatever sections the installation answers; it knows none by name.
 * Those with a state come first, and what nobody set is left out until asked for.
 */
export function SettingsSections({ sections }: { sections: SettingsSection[] }) {
  const [showDefaults, setShowDefaults] = useState(false)
  const shown = sections
    .map(section => ({ ...section, items: section.items.filter(item => showDefaults || !isPlainDefault(item)) }))
    .filter(section => section.health || section.items.length > 0)
    .sort((a, b) => Number(Boolean(b.health)) - Number(Boolean(a.health)))
  return (
    <>
      {sections.some(section => section.items.some(isPlainDefault)) && (
        <DataBodyTemplate.Group layout="stacked">
          <label className="flex w-fit items-center gap-2 text-sm">
            <Switch checked={showDefaults} onCheckedChange={setShowDefaults} />
            Show Defaults
          </label>
        </DataBodyTemplate.Group>
      )}
      {shown.map(section => (
        <DataBodyTemplate.Group key={section.title} layout="stacked" title={section.title}
          actions={section.health && <StatusBadge status={section.health.state} />}>
          {section.health?.message && <p role="alert" className="text-sm text-destructive wrap-anywhere">{section.health.message}</p>}
          <dl>
            {section.items.map(item => <ItemRow key={item.key ?? item.label} item={item} />)}
          </dl>
        </DataBodyTemplate.Group>
      ))}
    </>
  )
}
