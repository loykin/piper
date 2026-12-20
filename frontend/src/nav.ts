import type { ComponentType } from 'react'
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
