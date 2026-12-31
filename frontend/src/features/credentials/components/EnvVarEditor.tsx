import { Plus, Trash2 } from 'lucide-react'
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@loykin/designkit'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { credentialChoice } from '@/features/credentials/choice'
import { useCredential, useCredentials } from '@/features/credentials/hooks'
import type { ListQuery } from '@/lib/api'
import type { EnvVarDraft } from '@/shared/env'
import { ResourcePicker } from '@/shared/components/ResourcePicker'

interface EnvVarEditorProps {
  label?: string
  emptyText?: string
  items: EnvVarDraft[]
  /** The form's errors per row, from envVarSchema. */
  errors?: { [rowIndex: number]: { name?: { message?: string } } | undefined }
  onAdd: () => void
  onRemove: (rowIndex: number) => void
  onUpdate: (rowIndex: number, patch: Partial<EnvVarDraft>) => void
}

export function EnvVarEditor({
  label = 'Environment',
  emptyText = 'No environment variables.',
  items,
  errors,
  onAdd,
  onRemove,
  onUpdate,
}: EnvVarEditorProps) {
  return (
    <div>
      <div className="mb-2 flex items-center justify-between">
        <Label>{label}</Label>
        <Button type="button" variant="outline" size="sm" onClick={onAdd}>
          <Plus size={14} className="mr-1.5" /> Add
        </Button>
      </div>
      <div className="space-y-2">
        {items.length === 0 ? (
          <p className="text-sm text-muted-foreground">{emptyText}</p>
        ) : items.map((item, rowIndex) => {
          const error = errors?.[rowIndex]?.name?.message
          return (
            <div key={rowIndex} className="grid gap-2 rounded-md border border-border bg-background p-2">
              <div className="grid grid-cols-[minmax(0,1fr)_8rem_auto] gap-2">
                <Input
                  value={item.name}
                  placeholder="ENV_NAME"
                  onChange={event => onUpdate(rowIndex, { name: event.target.value })}
                />
                <Select
                  items={[{ value: 'value', label: 'Value' }, { value: 'credential', label: 'Credential' }]}
                  value={item.source}
                  onValueChange={value => onUpdate(rowIndex, {
                    source: (value ?? 'value') as EnvVarDraft['source'],
                  })}
                >
                  <SelectTrigger size="sm"><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectItem value="value">Value</SelectItem>
                    <SelectItem value="credential">Credential</SelectItem>
                  </SelectContent>
                </Select>
                <IconButton
                  icon={<Trash2 />}
                  label="Remove"
                  onClick={() => onRemove(rowIndex)}
                  className="text-destructive hover:bg-destructive/10"
                />
              </div>
              {item.source === 'credential' ? (
                <CredentialSource item={item} onUpdate={patch => onUpdate(rowIndex, patch)} />
              ) : (
                <Input
                  value={item.value}
                  placeholder="value"
                  onChange={event => onUpdate(rowIndex, { value: event.target.value })}
                />
              )}
              {error && <p className="text-sm text-destructive">{error}</p>}
            </div>
          )
        })}
      </div>
    </div>
  )
}

const useGenericCredentials = (query: ListQuery) => useCredentials({ ...query, kind: 'generic' })

/** One key of one credential, which the variable takes its value from. */
function CredentialSource({ item, onUpdate }: { item: EnvVarDraft; onUpdate: (patch: Partial<EnvVarDraft>) => void }) {
  const keys = useCredential(item.credentialName).data?.keys ?? []
  return (
    <div className="grid grid-cols-2 gap-2">
      <ResourcePicker
        noun="credentials"
        useRows={useGenericCredentials}
        choice={credential => credentialChoice(credential, item.credentialName)}
        value={item.credentialName}
        onChange={credentialName => onUpdate({ credentialName, credentialKey: '' })}
        placeholder="Select credential"
        aria-label="Credential"
        className="h-7"
      />
      <Select
        value={item.credentialKey}
        onValueChange={value => onUpdate({ credentialKey: value ?? '' })}
        disabled={!item.credentialName || keys.length === 0}
      >
        <SelectTrigger size="sm" aria-label="Key">
          <SelectValue placeholder="Select key" />
        </SelectTrigger>
        <SelectContent>
          {keys.map(key => <SelectItem key={key} value={key}>{key}</SelectItem>)}
        </SelectContent>
      </Select>
    </div>
  )
}
