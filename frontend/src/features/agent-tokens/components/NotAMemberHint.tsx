import { useProjectId } from '@/features/projects/context'
import { Link } from '@/lib/router'

/** Why a system admin who is not in the project cannot create a token, and where to change that. */
export function NotAMemberHint({ className }: { className?: string }) {
  return (
    <p className={className}>
      <Link to={`/projects/${useProjectId()}/members/new`} className="underline">Add yourself to the project</Link>
      {' '}to create a token: a token acts as you, up to your membership role.
    </p>
  )
}
