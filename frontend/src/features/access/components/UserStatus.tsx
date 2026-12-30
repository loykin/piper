import { Badge } from '@/components/ui/badge'
import type { User } from '../types'

export function UserStatus({ user }: { user: User }) {
  if (user.pending) return <Badge>Awaiting Approval</Badge>
  return user.disabled ? <Badge variant="secondary">Disabled</Badge> : <Badge variant="outline">Active</Badge>
}
