import type { ProjectMember, User } from '@/features/access/types'

/**
 * Builds the id → username map used to show execution actors. The execution
 * API returns user ids only: it is served by the project's owner Member,
 * which has no users. Names come from the control plane instead — the
 * project's members, plus the user directory when the viewer is a system
 * admin — so local and remote projects resolve the same way.
 */
export function buildActorNames(members: readonly ProjectMember[] = [], users: readonly User[] = []): Map<string, string> {
  const names = new Map<string, string>()
  for (const member of members) {
    if (member.username) names.set(member.user_id, member.username)
  }
  for (const account of users) names.set(account.id, account.username)
  return names
}

/** The display name of actor `id`: its username when known, else the raw id; '—' when there is no actor. */
export function actorDisplayName(names: ReadonlyMap<string, string>, id?: string): string {
  return id ? names.get(id) ?? id : '—'
}
