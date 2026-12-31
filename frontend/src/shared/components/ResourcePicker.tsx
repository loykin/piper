import { useState, type ReactNode } from 'react'
import { Combobox } from '@base-ui/react/combobox'
import type { UseQueryResult } from '@tanstack/react-query'
import { Check, ChevronDown } from 'lucide-react'
import { errorMessage } from '@/lib/format'
import type { ListQuery, Paged } from '@/lib/api'
import { cn } from '@/lib/utils'
import { useDebouncedValue } from '@/shared/hooks/useDebouncedValue'

const SHOWN = 50

export interface Choice {
  value: string
  label: string
  disabled?: boolean
}

interface ResourcePickerProps<T> {
  id?: string
  /** What the choices are, plural and in lower case: "git credentials". */
  noun: string
  /** The list's hook, asked for the rows that match what is typed. */
  useRows: (query: ListQuery) => UseQueryResult<Paged<T>>
  choice: (row: T) => Choice
  /** The value chosen, '' for none. */
  value: string
  /** How the chosen value is called, which may be on no page read here; its value when left out. */
  label?: string
  /** The row is undefined for one of `fixed`. */
  onChange: (value: string, row: T | undefined) => void
  /** Choices that are not rows, such as "none"; above the others. */
  fixed?: readonly Choice[]
  placeholder?: string
  disabled?: boolean
  className?: string
  'aria-label'?: string
  'aria-invalid'?: boolean
}

/**
 * Chooses one row of a list of the server, which it searches as you type. For
 * lists that grow with the project; a short fixed list is a Select.
 */
export function ResourcePicker<T>({
  id, noun, useRows, choice, value, label, onChange, fixed = [], placeholder = 'Select…', disabled, className, ...aria
}: ResourcePickerProps<T>) {
  const [typed, setTyped] = useState('')
  const search = useDebouncedValue(typed.trim())
  const query = useRows({ limit: SHOWN, search })
  const rows = query.data?.items ?? []
  const choices = rows.map(choice)
  const items = [...(typed ? [] : fixed), ...choices]
  const more = (query.data?.total ?? 0) - rows.length
  const known = [...fixed, ...choices].find(item => item.value === value)
  const chosen = known ?? (value ? { value, label: label ?? value } : null)

  let nothing: ReactNode = null
  if (query.isError) nothing = `Failed to load ${noun}: ${errorMessage(query.error)}`
  else if (query.isPending) nothing = 'Loading…'
  else if (items.length === 0) nothing = search ? `No ${noun} match.` : `No ${noun} yet.`

  return (
    <Combobox.Root<Choice>
      items={items}
      // The server filters.
      filter={null}
      value={chosen}
      onValueChange={next => { if (next) onChange(next.value, rows.find(row => choice(row).value === next.value)) }}
      isItemEqualToValue={(item, other) => item.value === other.value}
      itemToStringLabel={item => item.label}
      inputValue={typed}
      onInputValueChange={(text, { reason }) => { if (reason === 'input-change' || reason === 'input-clear') setTyped(text) }}
      onOpenChange={open => { if (!open) setTyped('') }}
      disabled={disabled}
    >
      <Combobox.Trigger
        id={id}
        className={cn(
          'flex h-8 w-full items-center justify-between gap-1.5 rounded-lg border border-input bg-background pr-2 pl-2.5 text-sm whitespace-nowrap transition-colors outline-none select-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 data-disabled:cursor-not-allowed data-disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-3 aria-invalid:ring-destructive/20 dark:bg-input/30',
          className,
        )}
        {...aria}
      >
        <span className={cn('min-w-0 truncate', !chosen && 'text-muted-foreground')}>{chosen?.label ?? placeholder}</span>
        <ChevronDown className="size-4 shrink-0 text-muted-foreground" />
      </Combobox.Trigger>
      <Combobox.Portal>
        <Combobox.Positioner className="isolate z-50" sideOffset={4}>
          <Combobox.Popup className="w-(--anchor-width) min-w-56 rounded-lg bg-popover text-popover-foreground shadow-md ring-1 ring-foreground/10">
            <Combobox.Input
              placeholder={`Search ${noun}…`}
              aria-label={`Search ${noun}`}
              className="h-9 w-full border-b border-border bg-transparent px-2.5 text-sm outline-none placeholder:text-muted-foreground"
            />
            <Combobox.List className="max-h-64 overflow-y-auto p-1">
              {(item: Choice) => (
                <Combobox.Item
                  key={item.value}
                  value={item}
                  disabled={item.disabled}
                  className="flex cursor-default items-center gap-1.5 rounded-md py-1 pr-1.5 pl-1.5 text-sm outline-hidden select-none data-disabled:opacity-50 data-highlighted:bg-accent data-highlighted:text-accent-foreground"
                >
                  <span className="min-w-0 flex-1 break-words">{item.label}</span>
                  <Combobox.ItemIndicator><Check className="size-4" /></Combobox.ItemIndicator>
                </Combobox.Item>
              )}
            </Combobox.List>
            <Combobox.Status className="px-2.5 text-xs text-muted-foreground">
              {nothing && <p className="pb-2">{nothing}</p>}
              {more > 0 && <p className="border-t border-border py-1.5">{more} more. Type to find them.</p>}
            </Combobox.Status>
          </Combobox.Popup>
        </Combobox.Positioner>
      </Combobox.Portal>
    </Combobox.Root>
  )
}
