import type { ReactElement } from 'react'
import {
  Badge, Button, Checkbox, Input, Popover, PopoverContent, PopoverTrigger,
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@loykin/designkit'
import { createShadcnAdapter } from '@loykin/gridkit/adapters/shadcn'

// GridKit's shadcn adapter speaks Radix, DesignKit is Base UI: a trigger takes
// its element as `render`, and a half-checked box is a prop of its own.
function GridPopoverTrigger({ children, className }: { asChild?: boolean; children: ReactElement; className?: string }) {
  return <PopoverTrigger className={className} render={children} />
}

function GridCheckbox({ checked, ...props }: { checked?: boolean | 'indeterminate' }) {
  return <Checkbox checked={checked === true} indeterminate={checked === 'indeterminate'} {...props} />
}

/** Draws every table's controls with DesignKit's components, as its consumer guide asks. */
export const gridkitAdapter = createShadcnAdapter({
  Badge, Button, Input, Checkbox: GridCheckbox,
  Popover, PopoverTrigger: GridPopoverTrigger, PopoverContent,
  Select, SelectTrigger, SelectValue, SelectContent, SelectItem,
}, { metrics: { cellPaddingX: 12 } })
