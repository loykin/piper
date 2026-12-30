/* eslint-disable react-refresh/only-export-components */
import { createContext, useContext, useState, type ReactNode } from 'react'
import { useRouteParam } from '@/lib/router'
import { useAuth } from '@/features/auth/context'
import { useProjects } from '@/features/projects/hooks'
import type { Project } from '@/features/projects/types'

interface ProjectContextValue {
  /** The project in the URL, else the last one opened, else the landing project. */
  projectId: string
  /** `default` if the caller is in it, else the first project in server order. */
  landingProjectId: string
  /** The caller's projects, as the server lists them (filtered and ordered). */
  projects: Project[]
  loading: boolean
  /** The list failed to load and there is none to show: an error, not "no access". */
  error: unknown
  retry: () => void
}

const ProjectContext = createContext<ProjectContextValue>({
  projectId: '',
  landingProjectId: '',
  projects: [],
  loading: true,
  error: null,
  retry: () => {},
})

/**
 * Owns the current project. Keyed by user id in the root layout, so the
 * remembered project starts over for a different identity.
 */
export function ProjectProvider({ children }: { children: ReactNode }) {
  const { user, loading: authLoading, loginRequired } = useAuth()
  // A user who must change their password first is refused everything else.
  const { data, isLoading, error, refetch } = useProjects(!authLoading && !loginRequired && !user?.must_change_password)
  const projects = data ?? []
  const projectIdFromRoute = useRouteParam('project_id')
  // The last project route seen, in memory only: system pages (Users,
  // Backends, Federation) keep the selector and project links on it.
  const [lastProjectId, setLastProjectId] = useState<string | undefined>(projectIdFromRoute)
  if (projectIdFromRoute && projectIdFromRoute !== lastProjectId) {
    setLastProjectId(projectIdFromRoute)
  }
  // A Home without a Local Member has no default project, and its
  // directory can be empty: the landing project is then '' and pages show
  // their no-project state.
  const landingProjectId = (projects.find(project => project.id === 'default') ?? projects[0])?.id ?? ''
  const remembered = projects.some(project => project.id === lastProjectId) ? lastProjectId : undefined
  const projectId = projectIdFromRoute ?? remembered ?? landingProjectId

  return (
    <ProjectContext.Provider value={{
      projectId,
      landingProjectId,
      projects,
      loading: authLoading || isLoading,
      error: data ? null : error,
      retry: () => void refetch(),
    }}>
      {children}
    </ProjectContext.Provider>
  )
}

export function useProjectId(): string {
  return useContext(ProjectContext).projectId
}

export function useProjectContext() {
  return useContext(ProjectContext)
}
