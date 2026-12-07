/* eslint-disable react-refresh/only-export-components */
import { createContext, Suspense, useContext, useEffect, useState } from 'react'
import {
  createRootRoute,
  createRoute,
  createRouter,
  lazyRouteComponent,
  Navigate,
  Outlet,
  RouterProvider,
  useRouter,
} from '@tanstack/react-router'
import { Link, useLocation, useNavigate } from '@/lib/router'
import { buttonVariants } from '@/components/ui/button'
import {
  SidebarProvider,
  Sidebar,
  SidebarContent,
  SidebarHeader,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupLabel,
  SidebarGroupContent,
  SidebarMenu,
  SidebarMenuItem,
  SidebarMenuButton,
  SidebarMenuSub,
  SidebarMenuSubItem,
  SidebarMenuSubButton,
  SidebarInset,
  SidebarRail,
  SidebarTrigger,
} from '@/components/ui/sidebar'
import { TooltipProvider } from '@/components/ui/tooltip'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger, DropdownMenuCheckboxItem } from '@/components/ui/dropdown-menu'
import { BellRing, CalendarClock, History, Server, BookOpen, HardDrive, Database, GitBranch, FlaskConical, LogOut, ChevronsUpDown, Moon, Sun, ShieldCheck, ChevronRight, KeyRound, UserRoundCog, UsersRound, Network, ListChecks, Plug, Activity } from 'lucide-react'
import { Collapsible, CollapsibleTrigger, CollapsibleContent } from '@/components/ui/collapsible'
import { ProjectSelector } from '@/features/projects/components/ProjectSelector'
import { ProjectProvider, useProjectContext } from '@/features/projects/context'
import { AuthProvider, useAuth } from '@/features/auth/context'
import { Skeleton } from '@/components/ui/skeleton'

const LoginPage              = lazyRouteComponent(() => import('@/pages/LoginPage'))
const NotebooksPage          = lazyRouteComponent(() => import('@/pages/notebooks/NotebooksPage'))
const NotebookCreatePage     = lazyRouteComponent(() => import('@/pages/notebooks/NotebookCreatePage'))
const NotebookVolumesPage    = lazyRouteComponent(() => import('@/pages/notebooks/NotebookVolumesPage'))
const NotebookHistoryPage    = lazyRouteComponent(() => import('@/pages/notebooks/NotebookHistoryPage'))
const NotebookExecutionsPage = lazyRouteComponent(() => import('@/pages/notebooks/NotebookExecutionsPage'))
const PipelinesListPage      = lazyRouteComponent(() => import('@/pages/pipelines/PipelinesListPage'))
const PipelineEditorPage     = lazyRouteComponent(() => import('@/pages/pipelines/PipelineEditorPage'))
const HistoryPage            = lazyRouteComponent(() => import('@/pages/pipelines/HistoryPage'))
const ExperimentsPage        = lazyRouteComponent(() => import('@/pages/pipelines/ExperimentsPage'))
const ExperimentCreatePage   = lazyRouteComponent(() => import('@/pages/pipelines/ExperimentCreatePage'))
const RunDetailPage          = lazyRouteComponent(() => import('@/pages/pipelines/RunDetailPage'))
const WorkflowsPage          = lazyRouteComponent(() => import('@/pages/schedules/WorkflowsPage'))
const WorkflowCreatePage     = lazyRouteComponent(() => import('@/pages/schedules/WorkflowCreatePage'))
const ScheduleDetailPage     = lazyRouteComponent(() => import('@/pages/schedules/ScheduleDetailPage'))
const ScheduleDeployPage     = lazyRouteComponent(() => import('@/pages/schedules/ScheduleDeployPage'))
const ServingPage            = lazyRouteComponent(() => import('@/pages/serving/ServingPage'))
const ServingCreatePage      = lazyRouteComponent(() => import('@/pages/serving/ServingCreatePage'))
const ServingHistoryPage     = lazyRouteComponent(() => import('@/pages/serving/ServingHistoryPage'))
const CredentialsPage        = lazyRouteComponent(() => import('@/pages/credentials/CredentialsPage'))
const CredentialCreatePage   = lazyRouteComponent(() => import('@/pages/credentials/CredentialCreatePage'))
const CredentialRotatePage   = lazyRouteComponent(() => import('@/pages/credentials/CredentialRotatePage'))
const AlertRulesPage         = lazyRouteComponent(() => import('@/pages/alerting/AlertRulesPage'))
const AlertRuleCreatePage    = lazyRouteComponent(() => import('@/pages/alerting/AlertRuleCreatePage'))
const StoragePage            = lazyRouteComponent(() => import('@/pages/system/StoragePage'))
const StatsBackendPage       = lazyRouteComponent(() => import('@/pages/system/StatsBackendPage'))
const UsersPage              = lazyRouteComponent(() => import('@/pages/system/UsersPage'))
const FederationMembersPage  = lazyRouteComponent(() => import('@/pages/system/FederationMembersPage'))
const UserCreatePage         = lazyRouteComponent(() => import('@/pages/system/UserCreatePage'))
const MembersPage            = lazyRouteComponent(() => import('@/pages/projects/MembersPage'))
const MemberCreatePage       = lazyRouteComponent(() => import('@/pages/projects/MemberCreatePage'))
const ProjectCreatePage      = lazyRouteComponent(() => import('@/pages/projects/ProjectCreatePage'))
const MLflowIntegrationsPage = lazyRouteComponent(() => import('@/pages/integrations/MLflowIntegrationsPage'))
const MLflowIntegrationCreatePage = lazyRouteComponent(() => import('@/pages/integrations/MLflowIntegrationCreatePage'))
const MLflowIntegrationEditPage = lazyRouteComponent(() => import('@/pages/integrations/MLflowIntegrationEditPage'))

type NavSubItem = {
  id: string
  label: string
  to: string
  exact?: boolean
  system?: boolean
}

type NavItem = {
  id: string
  label: string
  icon: React.ComponentType
  to?: string
  exact?: boolean
  /** System-level route — enabled even without a selected project. */
  system?: boolean
  /** Server capability the page's API needs; hidden when the server lacks it. */
  capability?: 'user_directory' | 'project_member_management' | 'federation'
  /** Nested sub-items rendered with SidebarMenuSub. */
  children?: NavSubItem[]
}

function navItems(projectId: string): { label: string; items: NavItem[] }[] {
  const base = `/projects/${projectId}`
  return [
    {
      label: 'Development',
      items: [
        { id: 'notebooks',        label: 'Notebooks', icon: BookOpen,  to: `${base}/notebooks` },
        { id: 'notebook-volumes', label: 'Volumes',   icon: HardDrive, to: `${base}/notebook-volumes` },
        { id: 'notebook-executions', label: 'MCP Executions', icon: ListChecks, to: `${base}/notebook-executions` },
        { id: 'notebook-history', label: 'Server History', icon: History, to: `${base}/notebooks/history`, exact: true },
      ],
    },
    {
      label: 'Pipelines',
      items: [
        { id: 'pipelines',   label: 'Templates',   icon: GitBranch,     to: `${base}/pipelines` },
        { id: 'schedules',   label: 'Schedules',   icon: CalendarClock, to: `${base}/schedules` },
        { id: 'history',     label: 'Run History', icon: History,       to: `${base}/history` },
        { id: 'experiments', label: 'Experiments', icon: FlaskConical,  to: `${base}/experiments` },
      ],
    },
    {
      label: 'Service',
      items: [
        { id: 'serving',         label: 'Serving',  icon: Server,  to: `${base}/serving`,         exact: true },
        { id: 'serving-history', label: 'Serving History', icon: History, to: `${base}/serving/history`, exact: true },
      ],
    },
    {
      label: 'Infrastructure',
      items: [
        { id: 'storage',  label: 'Storage',  icon: Database, to: `${base}/storage` },
        { id: 'stats-backend', label: 'Stats Backend', icon: Activity, to: `${base}/stats-backend` },
        { id: 'credentials', label: 'Credentials', icon: KeyRound, to: `${base}/credentials` },
        { id: 'integrations', label: 'Integrations', icon: Plug, to: `${base}/integrations/mlflow` },
        { id: 'alert-rules', label: 'Alert Rules', icon: BellRing, to: `${base}/alert-rules` },
        { id: 'members', label: 'Members', icon: UsersRound, to: `${base}/members`, capability: 'project_member_management' },
        { id: 'users', label: 'Users', icon: UserRoundCog, to: `/users`, system: true, capability: 'user_directory' },
        { id: 'federation-members', label: 'Federation Members', icon: Network, to: `/federation/members`, system: true, capability: 'federation' },
      ],
    },
  ]
}

interface ThemeContextValue {
  isDark: boolean
  toggleDark: (checked: boolean) => void
}

const ThemeContext = createContext<ThemeContextValue | null>(null)

function useAppTheme() {
  const value = useContext(ThemeContext)
  if (!value) throw new Error('useAppTheme must be used within RootLayout')
  return value
}

function initialDarkMode() {
  const saved = localStorage.getItem('piper-theme')
  if (saved === 'dark') return true
  if (saved === 'light') return false
  return window.matchMedia('(prefers-color-scheme: dark)').matches
}

function AppSidebar() {
  const location = useLocation()
  const navigate = useNavigate()
  const { projectId } = useProjectContext()
  const { user, capabilities, logout } = useAuth()
  // Trusted-mode servers don't register the user/member APIs at all, so a
  // menu entry for them would only lead to a 404 page.
  const groups = navItems(projectId).map(group => ({
    ...group,
    items: group.items.filter(item => !item.capability || capabilities?.[item.capability]),
  }))

  const { isDark, toggleDark } = useAppTheme()
  const router = useRouter()

  function preloadRoute(to?: string) {
    if (to) void router.preloadRoute({ to })
  }

  return (
    <>
      <SidebarHeader>
        <div className="px-1 pt-1">
          <ProjectSelector />
        </div>
      </SidebarHeader>

      <SidebarContent>
        {groups.map((group) => (
          <SidebarGroup key={group.label}>
            <SidebarGroupLabel>{group.label}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                {group.items.map((item) => {
                  if (item.id === 'users' && !user?.system_admin) return null
                  // System admins only; a trusted (no-auth) server has no accounts, so everyone is one.
                  if (item.id === 'federation-members' && capabilities?.authentication && !user?.system_admin) return null
                  if (item.children) {
                    const anyChildActive = item.children.some(c =>
                      location.pathname === c.to ||
                      location.pathname.startsWith(c.to + '/')
                    )
                    return (
                      <Collapsible key={item.id} defaultOpen className="group/collapsible">
                        <SidebarMenuItem>
                          <CollapsibleTrigger
                            render={
                              <SidebarMenuButton
                                isActive={anyChildActive}
                                disabled={!projectId && !item.system}
                              />
                            }
                          >
                            <item.icon />
                            <span>{item.label}</span>
                            <ChevronRight className="ml-auto transition-transform duration-200 group-data-open/collapsible:rotate-90" />
                          </CollapsibleTrigger>
                          <CollapsibleContent>
                            <SidebarMenuSub>
                              {item.children.map(child => {
                                const childActive = child.exact
                                  ? location.pathname === child.to
                                  : location.pathname === child.to ||
                                    location.pathname.startsWith(child.to + '/')
                                return (
                                  <SidebarMenuSubItem key={child.id}>
                                    <SidebarMenuSubButton
                                      isActive={childActive}
                                      onPointerEnter={() => preloadRoute(child.to)}
                                      onFocus={() => preloadRoute(child.to)}
                                      onClick={() => {
                                        if (projectId || child.system) void navigate(child.to)
                                      }}
                                      aria-disabled={!projectId && !child.system}
                                    >
                                      {child.label}
                                    </SidebarMenuSubButton>
                                  </SidebarMenuSubItem>
                                )
                              })}
                            </SidebarMenuSub>
                          </CollapsibleContent>
                        </SidebarMenuItem>
                      </Collapsible>
                    )
                  }

                  const isActive = item.exact
                    ? location.pathname === item.to
                    : location.pathname === item.to ||
                      (item.to != null && location.pathname.startsWith(item.to + '/'))
                  return (
                    <SidebarMenuItem key={item.id}>
                      <SidebarMenuButton
                        isActive={isActive}
                        onPointerEnter={() => preloadRoute(item.to)}
                        onFocus={() => preloadRoute(item.to)}
                        onClick={() => item.to && navigate(item.to)}
                        disabled={!projectId && !item.system}
                      >
                        <item.icon />
                        <span>{item.label}</span>
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  )
                })}
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        ))}
      </SidebarContent>

      <SidebarFooter>
        <SidebarMenu>
          <SidebarMenuItem>
            {user ? (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <SidebarMenuButton size="lg" className="w-full data-[popup-open]:bg-sidebar-accent" />
                  }
                >
                  <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-sidebar-primary text-sidebar-primary-foreground text-xs font-semibold">
                    {user.username.slice(0, 2).toUpperCase()}
                  </div>
                  <div className="min-w-0 flex-1 text-left">
                    <p className="truncate text-sm font-medium">{user.username}</p>
                    {user.system_admin && (
                      <p className="truncate text-xs text-muted-foreground">System Admin</p>
                    )}
                  </div>
                  <ChevronsUpDown className="ml-auto h-4 w-4 shrink-0 text-muted-foreground" />
                </DropdownMenuTrigger>
                <DropdownMenuContent side="top" align="start" className="w-56">
                  <DropdownMenuGroup>
                    <DropdownMenuLabel className="font-normal">
                      <div className="flex flex-col gap-0.5">
                        <span className="truncate text-sm font-medium">{user.username}</span>
                        {user.system_admin && (
                          <span className="flex items-center gap-1 text-xs text-muted-foreground">
                            <ShieldCheck className="h-3 w-3" /> System Admin
                          </span>
                        )}
                      </div>
                    </DropdownMenuLabel>
                  </DropdownMenuGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuCheckboxItem
                    checked={isDark}
                    onCheckedChange={toggleDark}
                  >
                    {isDark ? <Moon className="mr-2 h-4 w-4" /> : <Sun className="mr-2 h-4 w-4" />}
                    Dark Mode
                  </DropdownMenuCheckboxItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem
                    variant="destructive"
                    onClick={() => {
                      void logout().finally(() => navigate('/login', { replace: true }))
                    }}
                  >
                    <LogOut className="mr-2 h-4 w-4" />
                    Sign Out
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : capabilities?.authentication && capabilities.login_mode !== '' ? (
              <SidebarMenuButton onClick={() => navigate('/login')}>
                Sign In
              </SidebarMenuButton>
            ) : null}
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
    </>
  )
}

function PageLoadingSkeleton() {
  return (
    <div className="space-y-6 p-6" aria-label="Loading Page">
      <div className="space-y-2">
        <Skeleton className="h-7 w-48" />
        <Skeleton className="h-4 w-80 max-w-full" />
      </div>
      <div className="space-y-3">
        <Skeleton className="h-9 w-full" />
        <Skeleton className="h-9 w-full" />
        <Skeleton className="h-9 w-2/3" />
      </div>
    </div>
  )
}

function DelayedPageFallback() {
  const [visible, setVisible] = useState(false)

  useEffect(() => {
    const timer = window.setTimeout(() => setVisible(true), 180)
    return () => window.clearTimeout(timer)
  }, [])

  return visible ? <PageLoadingSkeleton /> : null
}

function RoutedContent() {
  const { user, capabilities, loading } = useAuth()

  if (loading) return <PageLoadingSkeleton />
  if (
    capabilities?.authentication &&
    capabilities.login_routes &&
    !user
  ) {
    return <Navigate to="/login" replace />
  }

  return (
    <Suspense fallback={<DelayedPageFallback />}>
      <Outlet />
    </Suspense>
  )
}

function RootLayout() {
  const [isDark, setIsDark] = useState(initialDarkMode)

  useEffect(() => {
    document.documentElement.classList.toggle('dark', isDark)
    localStorage.setItem('piper-theme', isDark ? 'dark' : 'light')
  }, [isDark])

  return (
    <ThemeContext.Provider value={{ isDark, toggleDark: setIsDark }}>
      <AuthProvider>
        <ProjectProvider>
          <Suspense fallback={<DelayedPageFallback />}>
            <Outlet />
          </Suspense>
        </ProjectProvider>
      </AuthProvider>
    </ThemeContext.Provider>
  )
}

function AppLayout() {
  return (
    <div className="h-screen">
      <TooltipProvider>
        <SidebarProvider className="h-screen">
          <Sidebar>
            <AppSidebar />
            <SidebarRail />
          </Sidebar>
          {/* min-w-0: as a flex item the inset otherwise grows to its widest
              unbreakable content (a long volume path in a Select, the editor's
              fixed-width panes) and pushes page actions off-screen. */}
          <SidebarInset className="min-w-0">
            <div className="flex flex-col flex-1 min-h-0">
              <div className="flex items-center border-b px-3 py-2 md:hidden">
                <SidebarTrigger />
              </div>
              <RoutedContent />
            </div>
          </SidebarInset>
        </SidebarProvider>
      </TooltipProvider>
    </div>
  )
}

function RootRedirect() {
  const { projectId, projects, loading } = useProjectContext()
  const { user, capabilities } = useAuth()
  if (loading) return null
  if (projectId) return <RedirectTo to={`/projects/${projectId}/schedules`} />
  const canManageProjects = !capabilities?.authentication || user?.system_admin === true
  // An empty directory: a Home without a Local Member starts with no
  // project at all, so whoever may create one is asked to.
  if (canManageProjects && projects.length === 0) return <NoProjectsNotice />
  if (user?.system_admin) return <RedirectTo to="/users" />
  return <NoProjectAccessNotice />
}

function NoProjectsNotice() {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-3 text-center">
      <h1 className="text-lg font-semibold">No Projects Yet</h1>
      <p className="max-w-sm text-sm text-muted-foreground">
        This Home has no projects. Create one and choose the Member that owns it.
      </p>
      <Link to="/projects/new" className={buttonVariants({ size: 'sm', className: 'mt-2' })}>Create Project</Link>
    </div>
  )
}

function NoProjectAccessNotice() {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-3 text-center">
      <h1 className="text-lg font-semibold">No Project Access</h1>
      <p className="max-w-sm text-sm text-muted-foreground">
        Your account isn't a member of any project yet. Ask a project or system admin to add you.
      </p>
    </div>
  )
}

function ProjectScopedFallback() {
  const { projectId } = useProjectContext()
  return <RedirectTo to={projectId ? `/projects/${projectId}/schedules` : '/'} />
}

function NotFoundPage({ homeTo }: { homeTo: string }) {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-3 text-center">
      <p className="text-sm font-medium text-muted-foreground">404</p>
      <h1 className="text-lg font-semibold">Page Not Found</h1>
      <p className="max-w-sm text-sm text-muted-foreground">
        The page you requested doesn't exist or may have been moved.
      </p>
      <Link to={homeTo} className={buttonVariants({ size: 'sm', className: 'mt-2' })}>Go Back</Link>
    </div>
  )
}

function LegacyProjectRedirect({ to }: { to: string }) {
  const { projectId } = useProjectContext()
  return <RedirectTo to={projectId ? `/projects/${projectId}/${to}` : '/'} />
}

// Keeps old `…/create` links working after the routes were renamed to the
// `…/new` convention every other create page uses. Preserves the query string
// (e.g. notebooks/create?volume=…).
function RenamedRouteRedirect({ to }: { to: string }) {
  const { projectId } = useProjectContext()
  const location = useLocation()
  return <RedirectTo to={`/projects/${projectId}/${to}${location.searchStr ?? ''}`} />
}

function AppNotFoundFallback() {
  const { projectId } = useProjectContext()
  return <NotFoundPage homeTo={projectId ? `/projects/${projectId}/schedules` : '/'} />
}

function RedirectTo({ to }: { to: string }) {
  const navigate = useNavigate()
  useEffect(() => {
    void navigate(to, { replace: true })
  }, [navigate, to])
  return null
}

const rootRoute = createRootRoute({
  component: RootLayout,
})

const appLayoutRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: 'app',
  component: AppLayout,
})

const indexRoute = createRoute({
  getParentRoute: () => appLayoutRoute,
  path: '/',
  component: RootRedirect,
})

const projectRoute = createRoute({
  getParentRoute: () => appLayoutRoute,
  path: 'projects/$project_id',
})

const projectRoutes = [
  createRoute({ getParentRoute: () => projectRoute, path: 'schedules', component: WorkflowsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'schedules/new', component: WorkflowCreatePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'schedules/create', component: () => <RenamedRouteRedirect to="schedules/new" /> }),
  createRoute({ getParentRoute: () => projectRoute, path: 'schedules/$id', component: ScheduleDetailPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'pipelines', component: PipelinesListPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'pipelines/editor', component: PipelineEditorPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'pipelines/$id/deploy', component: ScheduleDeployPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'history', component: HistoryPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'runs/$id', component: RunDetailPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'experiments', component: ExperimentsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'experiments/new', component: ExperimentCreatePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'credentials', component: CredentialsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'credentials/new', component: CredentialCreatePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'credentials/$name/rotate', component: CredentialRotatePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'alert-rules', component: AlertRulesPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'alert-rules/new', component: AlertRuleCreatePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'serving', component: ServingPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'serving/new', component: ServingCreatePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'serving/history', component: ServingHistoryPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'notebooks', component: NotebooksPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'notebooks/new', component: NotebookCreatePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'notebooks/create', component: () => <RenamedRouteRedirect to="notebooks/new" /> }),
  createRoute({ getParentRoute: () => projectRoute, path: 'notebooks/history', component: NotebookHistoryPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'notebook-executions', component: NotebookExecutionsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'notebook-volumes', component: NotebookVolumesPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'storage', component: StoragePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'stats-backend', component: StatsBackendPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'members', component: MembersPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'members/new', component: MemberCreatePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'integrations/mlflow', component: MLflowIntegrationsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'integrations/mlflow/new', component: MLflowIntegrationCreatePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'integrations/mlflow/$id/edit', component: MLflowIntegrationEditPage }),
  createRoute({ getParentRoute: () => projectRoute, path: '$', component: ProjectScopedFallback }),
]

const legacyProjectRoutes = [
  createRoute({ getParentRoute: () => appLayoutRoute, path: 'schedules', component: () => <LegacyProjectRedirect to="schedules" /> }),
  createRoute({ getParentRoute: () => appLayoutRoute, path: 'pipelines', component: () => <LegacyProjectRedirect to="pipelines" /> }),
  createRoute({ getParentRoute: () => appLayoutRoute, path: 'history', component: () => <LegacyProjectRedirect to="history" /> }),
  createRoute({ getParentRoute: () => appLayoutRoute, path: 'serving', component: () => <LegacyProjectRedirect to="serving" /> }),
  createRoute({ getParentRoute: () => appLayoutRoute, path: 'notebooks', component: () => <LegacyProjectRedirect to="notebooks" /> }),
  createRoute({ getParentRoute: () => appLayoutRoute, path: 'notebook-volumes', component: () => <LegacyProjectRedirect to="notebook-volumes" /> }),
  createRoute({ getParentRoute: () => appLayoutRoute, path: 'storage', component: () => <LegacyProjectRedirect to="storage" /> }),
]

const routeTree = rootRoute.addChildren([
  createRoute({ getParentRoute: () => rootRoute, path: 'login', component: LoginPage }),
  appLayoutRoute.addChildren([
    indexRoute,
    createRoute({ getParentRoute: () => appLayoutRoute, path: 'projects/new', component: ProjectCreatePage }),
    projectRoute.addChildren(projectRoutes),
    createRoute({ getParentRoute: () => appLayoutRoute, path: 'users', component: UsersPage }),
    createRoute({ getParentRoute: () => appLayoutRoute, path: 'users/new', component: UserCreatePage }),
    createRoute({ getParentRoute: () => appLayoutRoute, path: 'federation/members', component: FederationMembersPage }),
    ...legacyProjectRoutes,
    createRoute({ getParentRoute: () => appLayoutRoute, path: '$', component: AppNotFoundFallback }),
  ]),
])

export const router = createRouter({
  routeTree,
  basepath: '/ui',
  defaultPreload: 'intent',
  defaultPreloadDelay: 80,
})

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
}

export default function App() {
  return <RouterProvider router={router} />
}
