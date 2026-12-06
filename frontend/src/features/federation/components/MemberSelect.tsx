import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import type { MemberChoices } from '../hooks'

interface MemberSelectProps {
  id: string
  choices: MemberChoices
  value: string
  onValueChange: (memberId: string) => void
  invalid?: boolean
}

/** A Member of this Home, labelled with its connection status. */
export function MemberSelect({ id, choices, value, onValueChange, invalid }: MemberSelectProps) {
  const items = choices.members.map(member => ({ value: member.id, label: `${member.id} (${member.status})` }))
  return (
    <Select
      items={items}
      value={value}
      onValueChange={next => { if (next) onValueChange(next) }}
      disabled={choices.isLoading}
    >
      <SelectTrigger id={id} size="sm" aria-invalid={invalid}>
        <SelectValue placeholder={choices.isLoading ? 'Loading Members…' : 'Select a Member'} />
      </SelectTrigger>
      <SelectContent>
        {items.map(item => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
