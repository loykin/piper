import { describe, expect, it } from 'vitest'
import appSource from './App.tsx?raw'
import type { AuthCapabilities } from '@/features/auth/types'
import { navGroups, unavailablePage } from './nav'

const PROJECT = 'p1'
const groups = navGroups(PROJECT)
const items = groups.flatMap(g => g.items.map(item => ({ ...item, group: g.label })))

// Route paths registered under a parent route in App.tsx's route tree.
function routePaths(parent: string): Set<string> {
  const re = new RegExp(`getParentRoute: \\(\\) => ${parent}, path: '([^']+)'`, 'g')
  return new Set([...appSource.matchAll(re)].map(m => m[1]))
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

  it('keeps Uploads and Volumes only in Data', () => {
    const data = items.filter(i => i.label === 'Uploads' || i.label === 'Volumes')
    expect(data.map(i => i.label).sort()).toEqual(['Uploads', 'Volumes'])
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

  it('gates the agent token pages, not AI Agents, on agent_tokens', () => {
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
})
