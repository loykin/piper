import { Copy } from 'lucide-react'
import { DataBodyTemplate } from '@loykin/designkit'
import { IconButton } from '@/components/ui/icon-button'
import { cn } from '@/lib/utils'
import StatusBadge from '@/shared/components/StatusBadge'
import type { SettingsItem, SettingsSection } from '../types'

function ItemRow({ item }: { item: SettingsItem }) {
  return (
    <div className="grid gap-x-4 gap-y-0.5 border-b border-border py-2 last:border-b-0 md:grid-cols-[14rem_minmax(0,1fr)_minmax(0,18rem)]">
      <dt className="text-sm text-muted-foreground">{item.label}</dt>
      <dd className={cn('min-w-0 text-sm wrap-anywhere', !item.key && 'md:col-span-2')}>
        {item.value}
        {item.key && item.default && <span className="ml-2 text-xs text-muted-foreground">default</span>}
      </dd>
      {item.key && (
        <dd className="flex min-w-0 items-center gap-1 text-muted-foreground">
          <code className="min-w-0 text-xs wrap-anywhere">{item.key}</code>
          <IconButton icon={<Copy />} label={`Copy ${item.key}`} onClick={() => void navigator.clipboard.writeText(item.key ?? '')} />
        </dd>
      )}
    </div>
  )
}

/** Draws whatever sections the installation answers; it knows none by name. */
export function SettingsSections({ sections }: { sections: SettingsSection[] }) {
  return sections.map(section => (
    <DataBodyTemplate.Group key={section.title} layout="stacked" title={section.title}
      actions={section.health && <StatusBadge status={section.health.state} />}>
      {section.health?.message && <p role="alert" className="text-sm text-destructive wrap-anywhere">{section.health.message}</p>}
      <dl>
        {section.items.map(item => <ItemRow key={item.key ?? item.label} item={item} />)}
      </dl>
    </DataBodyTemplate.Group>
  ))
}
