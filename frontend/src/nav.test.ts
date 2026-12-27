import { describe, expect, it } from 'vitest'
import appSource from './App.tsx?raw'
import type { AuthCapabilities } from '@/features/auth/types'
import { navGroups, navLocation, pathInProject, unavailablePage } from './nav'

const PROJECT = 'p1'
const groups = navGroups(PROJECT)
const items = groups.flatMap(g => g.items.map(item => ({ ...item, group: g.label })))

// Every page module's source, for the breadcrumb check below.
const pageSources = import.meta.glob<string>('./pages/**/*.tsx', { query: '?raw', import: 'default', eager: true })

// The top-level elements of an array literal's source (`['a', f(b, c)]`
// → `'a'`, `f(b, c)`).
function topLevelElements(array: string): string[] {
  const out: string[] = []
  let depth = 0
  let current = ''
  for (const ch of array.slice(1, -1)) {
    if ('([{'.includes(ch)) depth++
    if (')]}'.includes(ch)) depth--
    if (ch === ',' && depth === 0) { out.push(current.trim()); current = ''; continue }
    current += ch
  }
  if (current.trim()) out.push(current.trim())
  return out
}

// Route paths registered under a parent route in App.tsx's route tree.
function routePaths(parent: string): Set<string> {
  const re = new RegExp(`getParentRoute: \\(\\) => ${parent}, path: '([^']+)'`, 'g')
  // '/' is the project itself: it only opens another page.
  return new Set([...appSource.matchAll(re)].map(m => m[1]).filter(path => path !== '/'))
}

describe('nav', () => {
  it('puts every system item in System, and nothing project-scoped there', () => {
    for (const item of items) {
      if (item.system) expect(item.group, item.id).toBe('System')
    }
    const system = groups.find(g => g.label === 'System')
    expect(system?.items.length).toBeGreaterThan(0)
    for (const item of system?.items ?? []) {
      expect(item.system, item.id).toBe(true)
      expect(item.to.startsWith('/projects/'), item.id).toBe(false)
    }
  })

  it('keeps Files and Notebook Volumes only in Data', () => {
    const data = items.filter(i => i.label === 'Files' || i.label === 'Notebook Volumes')
    expect(data.map(i => i.label).sort()).toEqual(['Files', 'Notebook Volumes'])
    for (const item of data) expect(item.group, item.id).toBe('Data')
  })

  it('has no duplicate labels, ids or groups', () => {
    const unique = (xs: string[]) => new Set(xs).size === xs.length
    expect(unique(items.map(i => i.label))).toBe(true)
    expect(unique(items.map(i => i.id))).toBe(true)
    expect(unique(groups.map(g => g.label))).toBe(true)
  })

  it('links every item to a registered route', () => {
    const project = routePaths('projectRoute')
    const app = new Set([...routePaths('appLayoutRoute'), ...routePaths('systemRoute')])
    expect(project.size).toBeGreaterThan(0)
    for (const item of items) {
      const prefix = `/projects/${PROJECT}/`
      if (item.to.startsWith(prefix)) {
        expect(project.has(item.to.slice(prefix.length)), item.to).toBe(true)
      } else {
        expect(app.has(item.to.slice(1)), item.to).toBe(true)
      }
    }
  })

  it('gates the agent token pages, not Agent Access, on agent_tokens', () => {
    const caps = (agentTokens: boolean) => ({ agent_tokens: agentTokens } as AuthCapabilities)
    const base = `/projects/${PROJECT}/agents`
    expect(items.find(i => i.id === 'agents')?.group).toBe('Development')
    expect(unavailablePage(PROJECT, base, caps(false))).toBeUndefined()
    expect(unavailablePage(PROJECT, `${base}/tokens/new`, caps(false))).toBe('Agent Tokens')
    expect(unavailablePage(PROJECT, `${base}/tokens/new`, caps(true))).toBeUndefined()
  })

  it('gated pages are routes under their item', () => {
    const project = routePaths('projectRoute')
    for (const item of items) {
      for (const page of item.gated ?? []) {
        expect(page.to.startsWith(item.to + '/'), page.to).toBe(true)
        const rest = page.to.slice(`/projects/${PROJECT}/`.length)
        expect([...project].some(path => path === rest || path.startsWith(rest + '/')), page.to).toBe(true)
      }
    }
  })

  // PageCrumbs starts every trail from navLocation (group / item), so a
  // page's crumbs and the sidebar cannot disagree as long as every routed
  // page is under exactly one nav item and no page retypes either label.
  it('puts every routed page under exactly one nav item', () => {
    // Routes with no sidebar item: project creation is reached from the
    // project switcher and the empty-directory notice, not the sidebar.
    const noNavItem = new Set(['projects/new'])
    const fill = (path: string) => path.replace(/\$[a-z_]+/g, 'x')
    const pages = [
      ...[...routePaths('projectRoute')].map(path => `/projects/${PROJECT}/${fill(path)}`),
      ...[...routePaths('systemRoute')].filter(path => !noNavItem.has(path)).map(path => `/${fill(path)}`),
    ].filter(path => !path.endsWith('/$'))
    expect(pages.length).toBeGreaterThan(20)
    for (const path of pages) {
      expect(navLocation(PROJECT, path), path).toBeDefined()
      expect(items.filter(item => path === item.to || path.startsWith(item.to + '/')), path).toHaveLength(1)
    }
    for (const path of noNavItem) expect(navLocation(PROJECT, `/${path}`), path).toBeUndefined()
  })

  it('stays on the same sidebar item when another project is chosen', () => {
    for (const item of items.filter(i => !i.system)) {
      const there = item.to.replace(`/${PROJECT}/`, '/p2/')
      expect(pathInProject(PROJECT, item.to, 'p2')).toBe(there)
      expect(pathInProject(PROJECT, `${item.to}/x`, 'p2')).toBe(there)
    }
    expect(pathInProject(PROJECT, '/users', 'p2')).toBe('/projects/p2')
    expect(pathInProject(PROJECT, '/projects/new', 'p2')).toBe('/projects/p2')
  })

  it('leaves group and item labels to PageCrumbs: no page passes one', () => {
    const labels = new Set([...groups.map(g => g.label), ...items.map(i => i.label)])
    const crumbProps = Object.entries(pageSources).flatMap(([file, source]) =>
      [...source.matchAll(/<PageCrumbs items=\{(\[[^]*?\])\} \/>/g)].map(m => ({ file, items: m[1] })))
    expect(crumbProps.length).toBeGreaterThan(20)
    for (const { file, items: crumbItems } of crumbProps) {
      for (const element of topLevelElements(crumbItems)) {
        const label = /^'([^']*)'$/.exec(element)?.[1] ?? /label: '([^']*)'/.exec(element)?.[1]
        expect(label !== undefined && labels.has(label), `${file}: ${crumbItems}`).toBe(false)
      }
    }
  })
})
