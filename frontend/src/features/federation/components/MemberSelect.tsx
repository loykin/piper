import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import type { MemberChoices } from '../hooks'

interface MemberSelectProps {
  id: string
  choices: MemberChoices
  value: string
  onValueChange: (memberId: string) => void
  invalid?: boolean
}

/**
 * A Member of this Home, labelled with its runtime and connection state. A
 * Member that is not connected is listed but cannot be picked: every call to it answers
 * 503. The page shows `choices.blockedReason` when none can be picked.
 */
export function MemberSelect({ id, choices, value, onValueChange, invalid }: MemberSelectProps) {
  const items = choices.members.map(member => ({ value: member.id, label: `${member.id} (${member.summary})`, disabled: member.disabled }))
  const blocked = !!choices.blockedReason
  return (
    <Select
      items={items}
      value={value}
      onValueChange={next => { if (next) onValueChange(next) }}
      disabled={choices.isLoading || blocked}
    >
      <SelectTrigger id={id} size="sm" aria-invalid={invalid || blocked}>
        <SelectValue placeholder={choices.isLoading ? 'Loading Members…' : blocked ? 'No Member Connected' : 'Select a Member'} />
      </SelectTrigger>
      <SelectContent>
        {items.map(item => (
          <SelectItem key={item.value} value={item.value} disabled={item.disabled}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
