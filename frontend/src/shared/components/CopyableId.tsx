import { Copy } from 'lucide-react'
import { IconButton } from '@/components/ui/icon-button'

/** A resource's full id with a copy button, for a detail page or panel titled by name. */
export function CopyableId({ id }: { id: string }) {
  return (
    <span className="flex items-center gap-2">
      <span className="break-all font-mono text-xs">{id}</span>
      <IconButton icon={<Copy />} label="Copy ID" onClick={() => void navigator.clipboard.writeText(id)} />
    </span>
  )
}
