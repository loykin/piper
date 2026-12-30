import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'
import { Button } from './button'
import { Tooltip, TooltipContent, TooltipTrigger } from './tooltip'

interface IconButtonProps {
  icon: ReactNode
  label: string
  /** What the action does, or why it is not available, after the label in the tooltip. */
  hint?: string
  onClick?: (e: React.MouseEvent<HTMLButtonElement>) => void
  disabled?: boolean
  className?: string
  variant?: 'ghost' | 'destructive'
}

/** Disabled, it still takes the pointer and focus: the tooltip is what says which action it is. */
export function IconButton({ icon, label, hint, onClick, disabled, className, variant = 'ghost' }: IconButtonProps) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Button
            type="button"
            aria-label={label}
            variant={variant}
            size="icon-sm"
            disabled={disabled}
            focusableWhenDisabled
            onClick={onClick}
            className={cn(className, 'aria-disabled:cursor-not-allowed aria-disabled:opacity-50 aria-disabled:hover:bg-transparent')}
          />
        }
      >
        {icon}
      </TooltipTrigger>
      <TooltipContent>{hint ? `${label}: ${hint}` : label}</TooltipContent>
    </Tooltip>
  )
}
