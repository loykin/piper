import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import { Input } from '@/components/ui/input'
import { cn } from '@/lib/utils'
import { paramChoices, type TemplateParam } from '../params'

const TEMPLATE_VALUE = 'Template Value'

/** The field for a run's value of a parameter: a list where the template names the choices. '' keeps the template's value. */
export function ParamInput({ param, value, onChange, id, label, placeholder, className }: {
  param: TemplateParam
  value: string
  onChange: (value: string) => void
  id?: string
  label?: string
  placeholder?: string
  className?: string
}) {
  const choices = paramChoices(param)
  if (choices.length === 0) {
    return (
      <Input id={id} aria-label={label} placeholder={placeholder} className={className}
        value={value} onChange={event => onChange(event.target.value)} />
    )
  }
  // A value from the JSON that is no choice stays visible; the server says what is wrong with it.
  const listed = value === '' || choices.includes(value) ? choices : [...choices, value]
  const items = [{ value: '', label: placeholder ? `${TEMPLATE_VALUE} (${placeholder})` : TEMPLATE_VALUE }, ...listed.map(choice => ({ value: choice, label: choice }))]
  return (
    <Select items={items} value={value} onValueChange={next => onChange(next ?? '')}>
      <SelectTrigger id={id} aria-label={label} className={cn('w-full', className)}><SelectValue /></SelectTrigger>
      <SelectContent>{items.map(item => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}</SelectContent>
    </Select>
  )
}
