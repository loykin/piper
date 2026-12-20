import { useState } from 'react'
import { Check, Copy } from 'lucide-react'
import { IconButton } from '@/components/ui/icon-button'
import { cn } from '@/lib/utils'

/**
 * Monospaced text with a copy button: an endpoint, a command, a config
 * snippet. `label` names what is copied ("Copy endpoint").
 */
export function CopyBlock({ text, label, className }: { text: string; label: string; className?: string }) {
  const [copied, setCopied] = useState(false)
  async function copy() {
    await navigator.clipboard.writeText(text)
    setCopied(true)
    window.setTimeout(() => setCopied(false), 1500)
  }
  return (
    <div className={cn('flex items-start gap-2 rounded-md border border-border bg-muted/40 py-1.5 pl-3 pr-1.5', className)}>
      <pre className="min-w-0 flex-1 overflow-x-auto whitespace-pre-wrap break-all py-1 font-mono text-xs">{text}</pre>
      <IconButton icon={copied ? <Check /> : <Copy />} label={copied ? 'Copied' : label} onClick={() => void copy()} />
    </div>
  )
}
