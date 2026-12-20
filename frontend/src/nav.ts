import type { ComponentType } from 'react'
import type { AuthCapabilities } from '@/features/auth/types'
import { BellRing, CalendarClock, Play, Server, BookOpen, HardDrive, Database, GitBranch, FlaskConical, KeyRound, UserRoundCog, UsersRound, Network, ListChecks, Plug, Activity } from 'lucide-react'

// The sidebar: every page has one place in it. Pure data, so nav.test.ts can
// check the grouping rules; App.tsx renders it.

export type NavItem = {
  id: string
  label: string
  icon: ComponentType
  to: string
  /** System-level page (not project-scoped): enabled without a selected
   *  project and shown only to system admins. Lives in the System group. */
  system?: boolean
  /** Server capability the page's API needs; hidden when the server lacks it. */
  capability?: 'user_directory' | 'project_member_management' | 'federation'
}

export type NavGroup = { label: string; items: NavItem[] }

/** Whether `pathname` is the item's page or one under it (`/users/new` is under Users). */
export function navItemContains(item: NavItem, pathname: string): boolean {
  return pathname === item.to || pathname.startsWith(item.to + '/')
}

/**
 * Whether the server offers what the item's pages need. A server without the
 * capability does not register the page's API at all, so the sidebar hides
 * the item and its pages show a notice rather than calls that can only 404.
 */
export function navItemAvailable(item: NavItem, capabilities: AuthCapabilities | null): boolean {
  return !item.capability || capabilities?.[item.capability] === true
}

/** The sidebar item whose pages `pathname` is in but the server does not offer, if any. */
export function unavailableNavItem(projectId: string, pathname: string, capabilities: AuthCapabilities | null): NavItem | undefined {
  return navGroups(projectId)
    .flatMap(group => group.items)
    .find(item => navItemContains(item, pathname) && !navItemAvailable(item, capabilities))
}

export function navGroups(projectId: string): NavGroup[] {
  const base = `/projects/${projectId}`
  return [
    {
      label: 'Development',
      items: [
        { id: 'notebooks',           label: 'Notebooks',      icon: BookOpen,   to: `${base}/notebooks` },
        { id: 'notebook-executions', label: 'MCP Executions', icon: ListChecks, to: `${base}/notebook-executions` },
      ],
    },
    {
      label: 'Pipelines',
      items: [
        { id: 'pipelines',   label: 'Templates',   icon: GitBranch,     to: `${base}/pipelines` },
        { id: 'schedules',   label: 'Schedules',   icon: CalendarClock, to: `${base}/schedules` },
        { id: 'runs',        label: 'Runs',        icon: Play,          to: `${base}/runs` },
        { id: 'experiments', label: 'Experiments', icon: FlaskConical,  to: `${base}/experiments` },
      ],
    },
    {
      label: 'Service',
      items: [
        { id: 'serving', label: 'Serving', icon: Server, to: `${base}/serving` },
      ],
    },
    {
      label: 'Data',
      items: [
        { id: 'uploads',          label: 'Uploads', icon: Database,  to: `${base}/uploads` },
        { id: 'notebook-volumes', label: 'Volumes', icon: HardDrive, to: `${base}/notebook-volumes` },
      ],
    },
    {
      label: 'Infrastructure',
      items: [
        { id: 'credentials',  label: 'Credentials',  icon: KeyRound,   to: `${base}/credentials` },
        { id: 'integrations', label: 'Integrations', icon: Plug,       to: `${base}/integrations/mlflow` },
        { id: 'alert-rules',  label: 'Alert Rules',  icon: BellRing,   to: `${base}/alert-rules` },
        { id: 'members',      label: 'Members',      icon: UsersRound, to: `${base}/members`, capability: 'project_member_management' },
      ],
    },
    {
      label: 'System',
      items: [
        { id: 'backends',           label: 'Backends',           icon: Activity,     to: '/backends',           system: true },
        { id: 'users',              label: 'Users',              icon: UserRoundCog, to: '/users',              system: true, capability: 'user_directory' },
        { id: 'federation-members', label: 'Federation Members', icon: Network,      to: '/federation/members', system: true, capability: 'federation' },
      ],
    },
  ]
}
