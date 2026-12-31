/* eslint-disable react-refresh/only-export-components */
import { createContext, Suspense, useContext, useEffect, useState, type ReactNode } from 'react'
import {
  createRootRoute,
  createRoute,
  createRouter,
  lazyRouteComponent,
  Outlet,
  RouterProvider,
  useRouter,
  useRouterState,
} from '@tanstack/react-router'
import { useStyleInjector } from '@loykin/designkit'
import { MAX_ROWS } from '@/lib/api'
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
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarInset,
  SidebarRail,
  SidebarTrigger,
} from '@/components/ui/sidebar'
import { TooltipProvider } from '@/components/ui/tooltip'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger, DropdownMenuCheckboxItem } from '@/components/ui/dropdown-menu'
import { BookOpen, LogOut, ChevronsUpDown, KeyRound, Moon, Sun, ShieldCheck } from 'lucide-react'
import { navGroups, navItemAvailable, navItemContains, navLocation, unavailablePage } from '@/nav'
import { ProjectSelector } from '@/features/projects/components/ProjectSelector'
import { ProjectProvider, useProjectContext, useProjectId } from '@/features/projects/context'
import { AuthProvider, useAuth, useIsSystemAdmin } from '@/features/auth/context'
import { loginPath } from '@/features/auth/returnTo'
import { useUsers } from '@/features/access/hooks'
import { requiredRole, useCan, useProjectRole } from '@/features/projects/access'
import type { ProjectOperation } from '@/lib/projectRoles.gen'
import { Skeleton } from '@/components/ui/skeleton'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'

const LoginPage              = lazyRouteComponent(() => import('@/pages/LoginPage'))
const PasswordPage           = lazyRouteComponent(() => import('@/pages/PasswordPage'))
const ForcedPasswordPage     = lazyRouteComponent(() => import('@/pages/PasswordPage'), 'ForcedPasswordPage')
const NotebooksPage          = lazyRouteComponent(() => import('@/pages/notebooks/NotebooksPage'))
const NotebookCreatePage     = lazyRouteComponent(() => import('@/pages/notebooks/NotebookCreatePage'))
const NotebookVolumesPage    = lazyRouteComponent(() => import('@/pages/notebooks/NotebookVolumesPage'))
const AgentsPage = lazyRouteComponent(() => import('@/pages/agents/AgentsPage'))
const AgentTokenCreatePage = lazyRouteComponent(() => import('@/pages/agents/AgentTokenCreatePage'))
const PipelinesListPage      = lazyRouteComponent(() => import('@/pages/pipelines/PipelinesListPage'))
const PipelineEditorPage     = lazyRouteComponent(() => import('@/pages/pipelines/PipelineEditorPage'))
const RunsPage               = lazyRouteComponent(() => import('@/pages/pipelines/RunsPage'))
const ExperimentsPage        = lazyRouteComponent(() => import('@/pages/pipelines/ExperimentsPage'))
const ExperimentCreatePage   = lazyRouteComponent(() => import('@/pages/pipelines/ExperimentCreatePage'))
const ExperimentComparePage  = lazyRouteComponent(() => import('@/pages/pipelines/ExperimentComparePage'))
const RunDetailPage          = lazyRouteComponent(() => import('@/pages/pipelines/RunDetailPage'))
const WorkflowsPage          = lazyRouteComponent(() => import('@/pages/schedules/WorkflowsPage'))
const WorkflowCreatePage     = lazyRouteComponent(() => import('@/pages/schedules/WorkflowCreatePage'))
const ScheduleDetailPage     = lazyRouteComponent(() => import('@/pages/schedules/ScheduleDetailPage'))
const ScheduleDeployPage     = lazyRouteComponent(() => import('@/pages/schedules/ScheduleDeployPage'))
const TensorBoardPage        = lazyRouteComponent(() => import('@/pages/tensorboard/TensorBoardPage'))
const TensorBoardCreatePage  = lazyRouteComponent(() => import('@/pages/tensorboard/TensorBoardCreatePage'))
const ServingPage            = lazyRouteComponent(() => import('@/pages/serving/ServingPage'))
const ServingCreatePage      = lazyRouteComponent(() => import('@/pages/serving/ServingCreatePage'))
const CredentialsPage        = lazyRouteComponent(() => import('@/pages/credentials/CredentialsPage'))
const CredentialCreatePage   = lazyRouteComponent(() => import('@/pages/credentials/CredentialCreatePage'))
const CredentialRotatePage   = lazyRouteComponent(() => import('@/pages/credentials/CredentialRotatePage'))
const AlertRulesPage         = lazyRouteComponent(() => import('@/pages/alerting/AlertRulesPage'))
const AlertRuleCreatePage    = lazyRouteComponent(() => import('@/pages/alerting/AlertRuleCreatePage'))
const ModelsPage             = lazyRouteComponent(() => import('@/pages/serving/ModelsPage'))
const FilesPage              = lazyRouteComponent(() => import('@/pages/data/FilesPage'))
const RetentionPage              = lazyRouteComponent(() => import('@/pages/data/RetentionPage'))
const BackendsPage           = lazyRouteComponent(() => import('@/pages/system/BackendsPage'))
const UsersPage              = lazyRouteComponent(() => import('@/pages/system/UsersPage'))
const FederationMembersPage  = lazyRouteComponent(() => import('@/pages/system/FederationMembersPage'))
const UserCreatePage         = lazyRouteComponent(() => import('@/pages/system/UserCreatePage'))
const MembersPage            = lazyRouteComponent(() => import('@/pages/projects/MembersPage'))
const MemberCreatePage       = lazyRouteComponent(() => import('@/pages/projects/MemberCreatePage'))
const ProjectCreatePage      = lazyRouteComponent(() => import('@/pages/projects/ProjectCreatePage'))
const MLflowIntegrationsPage = lazyRouteComponent(() => import('@/pages/integrations/MLflowIntegrationsPage'))
const MLflowIntegrationCreatePage = lazyRouteComponent(() => import('@/pages/integrations/MLflowIntegrationCreatePage'))
const MLflowIntegrationEditPage = lazyRouteComponent(() => import('@/pages/integrations/MLflowIntegrationEditPage'))

const USER_GUIDE_URL = 'https://github.com/loykin/piper/tree/master/docs/guide'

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

// Nobody is told when somebody signs up, so the menu shows how many wait.
function PendingUsersBadge() {
  const { capabilities } = useAuth()
  // Those who wait come first.
  const { data } = useUsers({ limit: MAX_ROWS }, capabilities?.sign_up === true)
  const waiting = data?.items.filter(user => user.pending).length ?? 0
  return waiting > 0 && <SidebarMenuBadge aria-label={`${waiting} awaiting approval`}>{waiting}</SidebarMenuBadge>
}

function AppSidebar() {
  const location = useLocation()
  const navigate = useNavigate()
  const { projectId } = useProjectContext()
  const { user, capabilities, logout } = useAuth()
  const isSystemAdmin = useIsSystemAdmin()
  const can = useCan()
  // Pages the server does not offer (trusted mode registers no user or
  // member API) are hidden; RoutedContent shows a notice if one is opened by
  // URL. System pages are for system admins (SystemLayout).
  const groups = navGroups(projectId)
    .map(group => ({
      ...group,
      items: group.items.filter(item =>
        navItemAvailable(item, capabilities) && (!item.system || isSystemAdmin) && (!item.requires || can(item.requires))),
    }))
    .filter(group => group.items.length > 0)

  const { isDark, toggleDark } = useAppTheme()
  const router = useRouter()

  function preloadRoute(to: string) {
    void router.preloadRoute({ to })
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
                  const isActive = navItemContains(item, location.pathname)
                  return (
                    <SidebarMenuItem key={item.id}>
                      <SidebarMenuButton
                        isActive={isActive}
                        onPointerEnter={() => preloadRoute(item.to)}
                        onFocus={() => preloadRoute(item.to)}
                        onClick={() => navigate(item.to)}
                        disabled={!projectId && !item.system}
                      >
                        <item.icon />
                        <span>{item.label}</span>
                      </SidebarMenuButton>
                      {item.id === 'users' && <PendingUsersBadge />}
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
            <SidebarMenuButton render={<a href={USER_GUIDE_URL} target="_blank" rel="noreferrer" />}>
              <BookOpen />
              <span>User Guide</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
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
                    {isSystemAdmin && (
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
                        {isSystemAdmin && (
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
                  {capabilities?.login_mode === 'password' && (
                    <DropdownMenuItem onClick={() => navigate('/password')}>
                      <KeyRound className="mr-2 h-4 w-4" />
                      Change Password
                    </DropdownMenuItem>
                  )}
                  <DropdownMenuItem
                    variant="destructive"
                    // Signed out, RoutedContent sends the tab to the login screen.
                    onClick={() => void logout()}
                  >
                    <LogOut className="mr-2 h-4 w-4" />
                    Sign Out
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : capabilities?.login_mode ? (
              <SidebarMenuButton onClick={() => navigate('/login')}>
                Sign In
              </SidebarMenuButton>
            ) : (
              // A server without login has no account menu to hold it.
              <SidebarMenuButton aria-pressed={isDark} onClick={() => toggleDark(!isDark)}>
                {isDark ? <Moon /> : <Sun />}
                <span>Dark Mode</span>
              </SidebarMenuButton>
            )}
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

// The login page returns to the address that was asked for, unless the user
// signed out: whoever signs in next starts from their own landing page.
function RedirectToLogin() {
  const { signedOut } = useAuth()
  const [to] = useState(() => signedOut ? '/login' : loginPath(window.location))
  return <RedirectTo to={to} />
}

function RoutedContent() {
  const { loading, loginRequired } = useAuth()

  if (loading) return <PageLoadingSkeleton />
  if (loginRequired) {
    return <RedirectToLogin />
  }

  return (
    <Suspense fallback={<DelayedPageFallback />}>
      <CapabilityGate />
    </Suspense>
  )
}

// The sidebar's rule, for a page opened by URL: a page the server does not
// offer (its sidebar item's capability) shows a notice instead of calls that
// can only 404.
function CapabilityGate() {
  const { capabilities } = useAuth()
  const { projectId } = useProjectContext()
  const location = useLocation()
  const unavailable = unavailablePage(projectId, location.pathname, capabilities)
  if (unavailable) return <UnavailableNotice label={unavailable} />
  return <Outlet />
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
        <IdentityProjectProvider>
          <div className="h-screen">
            <Suspense fallback={<DelayedPageFallback />}>
              <Outlet />
            </Suspense>
          </div>
        </IdentityProjectProvider>
      </AuthProvider>
    </ThemeContext.Provider>
  )
}

// One ProjectProvider per identity: signing in as someone else starts from
// their own landing project, never the previous user's.
function IdentityProjectProvider({ children }: { children: ReactNode }) {
  const { user } = useAuth()
  return <ProjectProvider key={user?.id ?? 'anonymous'}>{children}</ProjectProvider>
}

function AppLayout() {
  const { user } = useAuth()
  // Not a route: whatever page was asked for opens once the password is changed.
  if (user?.must_change_password) return <ForcedPasswordPage />
  return (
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
  )
}

function RootRedirect() {
  const { projectId, loading, error, retry } = useProjectContext()
  const isSystemAdmin = useIsSystemAdmin()
  if (loading) return null
  if (error) return <ProjectListError error={error} retry={retry} />
  if (projectId) return <RedirectTo to={`/projects/${projectId}`} />
  // No project to land on. A system admin sees every project, so the
  // directory is empty (a Home without a Local Member starts that way) and
  // they are asked to create one; anyone else is in no project yet.
  return isSystemAdmin ? <NoProjectsNotice /> : <NoProjectAccessNotice />
}

// The project list did not load: a server error, not "no access".
function ProjectListError({ error, retry }: { error: unknown; retry: () => void }) {
  return (
    <div className="p-6">
      <QueryErrorNotice message="Failed to load your projects" error={error} onRetry={retry} />
    </div>
  )
}

function UnavailableNotice({ label }: { label: string }) {
  const { projectId } = useProjectContext()
  return (
    <div className="flex h-full flex-col items-center justify-center gap-3 text-center">
      <h1 className="text-lg font-semibold">Not Available on This Server</h1>
      <p className="max-w-sm text-sm text-muted-foreground">
        This server doesn't offer {label} (it is turned off in this server's configuration).
      </p>
      <Link to={projectId ? `/projects/${projectId}` : '/'} className={buttonVariants({ size: 'sm', className: 'mt-2' })}>Go Back</Link>
    </div>
  )
}

// The layout of every system route (users, Members of this Home, backends,
// project creation): system admins only. The server enforces it; this shows
// one notice instead of a page of 403s.
function SystemLayout() {
  const isSystemAdmin = useIsSystemAdmin()
  const { projectId } = useProjectContext()
  if (!isSystemAdmin) {
    return (
      <div className="flex h-full flex-col items-center justify-center gap-3 text-center">
        <h1 className="text-lg font-semibold">System Admin Required</h1>
        <p className="max-w-sm text-sm text-muted-foreground">
          This page is for system admins. Ask a system admin if you need it.
        </p>
        <Link to={projectId ? `/projects/${projectId}` : '/'} className={buttonVariants({ size: 'sm', className: 'mt-2' })}>Go Back</Link>
      </div>
    )
  }
  return <Outlet />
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

// The layout of every /projects/$project_id route: the route's project must
// be one of the caller's, and a create/edit route's `staticData.requires`
// must be allowed by the caller's role there. The server enforces both; this
// shows one notice instead of a page of 403s.
function ProjectLayout() {
  const { projectId, landingProjectId, projects, loading, error, retry } = useProjectContext()
  const role = useProjectRole()
  const can = useCan()
  const { pathname } = useLocation()
  // The route's own operation, else the one its whole sidebar item needs.
  const routeRequires = useRouterState({ select: state => state.matches.at(-1)?.staticData.requires })
  const requires = routeRequires ?? navLocation(projectId, pathname)?.item.requires
  if (loading) return <DelayedPageFallback />
  if (error) return <ProjectListError error={error} retry={retry} />
  if (!projects.some(project => project.id === projectId)) {
    return <NoAccessToProjectNotice projectId={projectId} landingProjectId={landingProjectId} />
  }
  if (requires && !can(requires)) {
    return <RoleNotice projectId={projectId} role={role} requires={requires} />
  }
  return <Outlet />
}

// Where a project opens. Every link to a project as a whole is
// `/projects/<id>`; only this names the page.
function ProjectHome() {
  return <RedirectTo to={`/projects/${useProjectId()}/pipelines`} />
}

function NoAccessToProjectNotice({ projectId, landingProjectId }: { projectId: string; landingProjectId: string }) {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-3 text-center">
      <h1 className="text-lg font-semibold">No Access to This Project</h1>
      <p className="max-w-sm text-sm text-muted-foreground">
        Project "{projectId}" doesn't exist or your account isn't a member of it.
      </p>
      <Link
        to={landingProjectId ? `/projects/${landingProjectId}` : '/'}
        className={buttonVariants({ size: 'sm', className: 'mt-2' })}
      >
        Go to Your Projects
      </Link>
    </div>
  )
}

function RoleNotice({ projectId, role, requires }: { projectId: string; role: string | null; requires: ProjectOperation }) {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-3 text-center">
      <h1 className="text-lg font-semibold">Role Required</h1>
      <p className="max-w-sm text-sm text-muted-foreground">
        This page needs the {requiredRole(requires)} role in project "{projectId}". Your role is {role ?? 'none'}.
      </p>
      <Link to={`/projects/${projectId}`} className={buttonVariants({ size: 'sm', className: 'mt-2' })}>Go Back</Link>
    </div>
  )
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

function AppNotFoundFallback() {
  const { projectId } = useProjectContext()
  return <NotFoundPage homeTo={projectId ? `/projects/${projectId}` : '/'} />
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

const passwordRoute = createRoute({ getParentRoute: () => appLayoutRoute, path: '/password', component: PasswordPage })

const systemRoute = createRoute({
  getParentRoute: () => appLayoutRoute,
  id: 'system',
  component: SystemLayout,
})

const systemRoutes = [
  createRoute({ getParentRoute: () => systemRoute, path: 'projects/new', component: ProjectCreatePage }),
  createRoute({ getParentRoute: () => systemRoute, path: 'users', component: UsersPage }),
  createRoute({ getParentRoute: () => systemRoute, path: 'users/new', component: UserCreatePage }),
  createRoute({ getParentRoute: () => systemRoute, path: 'federation/members', component: FederationMembersPage }),
  createRoute({ getParentRoute: () => systemRoute, path: 'backends', component: BackendsPage }),
]

const projectRoute = createRoute({
  getParentRoute: () => appLayoutRoute,
  path: 'projects/$project_id',
  component: ProjectLayout,
})

const projectRoutes = [
  createRoute({ getParentRoute: () => projectRoute, path: '/', component: ProjectHome }),
  createRoute({ getParentRoute: () => projectRoute, path: 'schedules', component: WorkflowsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'schedules/new', component: WorkflowCreatePage, staticData: { requires: 'POST /schedules' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'schedules/$id', component: ScheduleDetailPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'pipelines', component: PipelinesListPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'pipelines/editor', component: PipelineEditorPage, staticData: { requires: 'POST /pipeline-templates' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'pipelines/$id/deploy', component: ScheduleDeployPage, staticData: { requires: 'POST /pipeline-templates/{id}/deploy' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'runs', component: RunsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'runs/$id', component: RunDetailPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'experiments', component: ExperimentsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'experiments/new', component: ExperimentCreatePage, staticData: { requires: 'POST /pipeline-templates/{id}/sweep' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'experiments/$name/compare', component: ExperimentComparePage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'credentials', component: CredentialsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'credentials/new', component: CredentialCreatePage, staticData: { requires: 'POST /credentials' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'credentials/$name/rotate', component: CredentialRotatePage, staticData: { requires: 'POST /credentials/{name}/rotate' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'alert-rules', component: AlertRulesPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'alert-rules/new', component: AlertRuleCreatePage, staticData: { requires: 'POST /alert-rules' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'tensorboards', component: TensorBoardPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'tensorboards/new', component: TensorBoardCreatePage, staticData: { requires: 'POST /tensorboards' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'serving', component: ServingPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'serving/new', component: ServingCreatePage, staticData: { requires: 'POST /services' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'notebooks', component: NotebooksPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'notebooks/new', component: NotebookCreatePage, staticData: { requires: 'POST /notebooks' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'agents', component: AgentsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'agents/tokens/new', component: AgentTokenCreatePage, staticData: { requires: 'POST /agent-tokens' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'notebook-volumes', component: NotebookVolumesPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'uploads', component: ModelsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'files', component: FilesPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'files/$', component: FilesPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'retention', component: RetentionPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'members', component: MembersPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'members/new', component: MemberCreatePage, staticData: { requires: 'POST /members' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'integrations/mlflow', component: MLflowIntegrationsPage }),
  createRoute({ getParentRoute: () => projectRoute, path: 'integrations/mlflow/new', component: MLflowIntegrationCreatePage, staticData: { requires: 'POST /mlflow-integrations' } }),
  createRoute({ getParentRoute: () => projectRoute, path: 'integrations/mlflow/$id/edit', component: MLflowIntegrationEditPage, staticData: { requires: 'PUT /mlflow-integrations/{id}' } }),
  createRoute({ getParentRoute: () => projectRoute, path: '$', component: AppNotFoundFallback }),
]

const routeTree = rootRoute.addChildren([
  createRoute({ getParentRoute: () => rootRoute, path: 'login', component: LoginPage }),
  appLayoutRoute.addChildren([
    indexRoute,
    passwordRoute,
    systemRoute.addChildren(systemRoutes),
    projectRoute.addChildren(projectRoutes),
    createRoute({ getParentRoute: () => appLayoutRoute, path: '$', component: AppNotFoundFallback }),
  ]),
])

export const router = createRouter({
  routeTree,
  basepath: '/ui',
  // The search of an address is plain text: the default writes "2" as a JSON string.
  parseSearch: search => Object.fromEntries(new URLSearchParams(search)),
  stringifySearch: search => {
    const text = new URLSearchParams(Object.entries(search).filter(([, value]) => value !== undefined)).toString()
    return text && `?${text}`
  },
  defaultPreload: 'intent',
  defaultPreloadDelay: 80,
})

declare module '@tanstack/react-router' {
  interface Register {
    router: typeof router
  }
  interface StaticDataRouteOption {
    /** The project operation a create/edit route performs; ProjectLayout checks the caller's role allows it. */
    requires?: ProjectOperation
  }
}

export default function App() {
  // DesignKit's blue, light and dark. Without it the primary color is black.
  useStyleInjector()
  return <RouterProvider router={router} />
}
