import type { ComponentType } from 'react'
import type { AuthCapabilities } from '@/features/auth/types'
import type { ProjectOperation } from '@/lib/projectRoles.gen'
import { BellRing, CalendarClock, Play, Server, BookOpen, HardDrive, Package, GitBranch, FlaskConical, ChartLine, KeyRound, UserRoundCog, UsersRound, Network, Plug, Bot, FolderOpen, History, SlidersHorizontal } from 'lucide-react'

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
  capability?: Capability
  /** The operation the item's pages are for; hidden from a role that may not do it. */
  requires?: ProjectOperation
  /**
   * Pages under the item (`to` and everything below it) that need a
   * capability the item itself does not. The item stays; these pages show
   * the notice, and the item's page leaves out what links to them.
   */
  gated?: { to: string; label: string; capability: Capability }[]
}

/** A server capability (GET /api/capabilities) that decides whether pages exist. */
export type Capability = 'user_directory' | 'project_member_management' | 'federation' | 'agent_tokens'

export type NavGroup = { label: string; items: NavItem[] }

/** Whether `pathname` is the item's page or one under it (`/users/new` is under Users). */
export function navItemContains(item: NavItem, pathname: string): boolean {
  return pathUnder(item.to, pathname)
}

function pathUnder(to: string, pathname: string): boolean {
  return pathname === to || pathname.startsWith(to + '/')
}

/** Whether the server reports `capability` (no capability needed → true). */
function offers(capabilities: AuthCapabilities | null, capability: Capability | undefined): boolean {
  return !capability || capabilities?.[capability] === true
}

/**
 * Whether the server offers what the item's pages need. A server without the
 * capability does not register the page's API at all, so the sidebar hides
 * the item and its pages show a notice rather than calls that can only 404.
 */
export function navItemAvailable(item: NavItem, capabilities: AuthCapabilities | null): boolean {
  return offers(capabilities, item.capability)
}

/**
 * The sidebar item `pathname` is in (its page or one under it) and that
 * item's group, if any. Page breadcrumbs start from it (PageCrumbs), so a
 * page never names its own group or section.
 */
export function navLocation(projectId: string, pathname: string): { group: NavGroup; item: NavItem } | undefined {
  for (const group of navGroups(projectId)) {
    const item = group.items.find(candidate => navItemContains(candidate, pathname))
    if (item) return { group, item }
  }
  return undefined
}

/**
 * Where choosing project `nextId` leads from `pathname`: the page of the same
 * sidebar item, since a run or notebook open now is not in the other project.
 * The project itself, from a page that belongs to no project.
 */
export function pathInProject(projectId: string, pathname: string, nextId: string): string {
  const id = navLocation(projectId, pathname)?.item.id
  const item = navGroups(nextId).flatMap(group => group.items).find(candidate => candidate.id === id)
  return item && !item.system ? item.to : `/projects/${nextId}`
}

/**
 * The name of what `pathname` is in but the server does not offer, if any: a
 * sidebar item without its capability, or a gated page under an item. The
 * page notice (App.tsx) and any page that links to a gated page use it.
 */
export function unavailablePage(projectId: string, pathname: string, capabilities: AuthCapabilities | null): string | undefined {
  const item = navLocation(projectId, pathname)?.item
  if (!item) return undefined
  if (!navItemAvailable(item, capabilities)) return item.label
  return item.gated?.find(page => pathUnder(page.to, pathname) && !offers(capabilities, page.capability))?.label
}

export function navGroups(projectId: string): NavGroup[] {
  const base = `/projects/${projectId}`
  return [
    {
      label: 'Development',
      items: [
        { id: 'notebooks',           label: 'Notebooks',      icon: BookOpen,   to: `${base}/notebooks` },
        {
          id: 'agents', label: 'Agent Access', icon: Bot, to: `${base}/agents`,
          // The token API exists only where the server issues agent tokens
          // (not in trusted mode); the endpoint and executions always do.
          gated: [{ to: `${base}/agents/tokens`, label: 'Agent Tokens', capability: 'agent_tokens' }],
        },
      ],
    },
    {
      label: 'Pipelines',
      items: [
        { id: 'pipelines',   label: 'Templates',   icon: GitBranch,     to: `${base}/pipelines` },
        { id: 'schedules',   label: 'Schedules',   icon: CalendarClock, to: `${base}/schedules` },
        { id: 'runs',        label: 'Runs',        icon: Play,          to: `${base}/runs` },
        { id: 'experiments', label: 'Experiments', icon: FlaskConical,  to: `${base}/experiments` },
        { id: 'tensorboards', label: 'TensorBoard', icon: ChartLine,    to: `${base}/tensorboards` },
      ],
    },
    {
      label: 'Service',
      items: [
        { id: 'serving', label: 'Serving', icon: Server,  to: `${base}/serving` },
        // Uploads (the API's name): models people bring, for a service to serve.
        { id: 'models',  label: 'Models',  icon: Package, to: `${base}/uploads` },
      ],
    },
    {
      label: 'Data',
      items: [
        { id: 'files',            label: 'Files',   icon: FolderOpen, to: `${base}/files`, requires: 'GET /files' },
        { id: 'notebook-volumes', label: 'Notebook Volumes', icon: HardDrive, to: `${base}/notebook-volumes` },
        { id: 'retention',        label: 'Retention', icon: History, to: `${base}/retention` },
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
        { id: 'settings',           label: 'Settings',           icon: SlidersHorizontal, to: '/settings',           system: true },
        { id: 'users',              label: 'Users',              icon: UserRoundCog, to: '/users',              system: true, capability: 'user_directory' },
        { id: 'federation-members', label: 'Federation Members', icon: Network,      to: '/federation/members', system: true, capability: 'federation' },
      ],
    },
  ]
}
