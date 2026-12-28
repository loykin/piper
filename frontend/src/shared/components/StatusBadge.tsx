import { StatusBadge as ToneBadge } from '@loykin/designkit'
import { LIVE_STATUSES, statusTone } from '@/shared/status'

/** A backend status as a badge in its tone; `label` replaces the raw status as the text. */
export default function StatusBadge({ status, label }: { status: string; label?: string }) {
  return (
    <ToneBadge tone={statusTone(status)}>
      {LIVE_STATUSES.has(status) && <span className="h-1.5 w-1.5 rounded-full bg-current animate-pulse" />}
      {label ?? status}
    </ToneBadge>
  )
}
