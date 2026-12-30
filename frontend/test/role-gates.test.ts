import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { describe, expect, it } from 'vitest'

// Role-aware UI (docs/playbooks/frontend/resource-pages.md "Role-aware
// actions"): an action the caller's role does not allow is not rendered, and
// a create/edit route declares the operation it performs. These checks read
// the source, so they prove presence, not that the right operation guards the
// right button — e2e-auth/project-viewer.spec.ts covers the behavior.

const SRC = join(import.meta.dirname, '../src')

function files(dir: string, ext: string): string[] {
  return readdirSync(dir).flatMap((name: string) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return files(path, ext)
    return path.endsWith(ext) && !path.includes('.test.') ? [path] : []
  })
}

const rel = (path: string) => relative(SRC, path)
const read = (path: string) => readFileSync(path, 'utf8')

/** Top-level functions of a module, name → body (up to the next one). */
function functions(source: string): Map<string, string> {
  const out = new Map<string, string>()
  const starts = [...source.matchAll(/^(?:export )?(?:async )?function (\w+)/gm)]
  starts.forEach((match, i) => {
    out.set(match[1], source.slice(match.index, starts[i + 1]?.index ?? source.length))
  })
  return out
}

// Mutations every project role may perform; the components calling them
// need no role check. Opening a viewer is `viewer`.
const OPEN_TO_EVERY_ROLE = new Set(['useOpenViewer'])

/**
 * Exported hooks of features/*\/hooks.ts that run a project mutation: they
 * call useMutation (directly or through a helper in the same file) for the
 * current project (useProjectId). System mutations (users, projects, the
 * Member's system credentials) are guarded by useIsSystemAdmin instead.
 */
function projectMutationHooks(): Set<string> {
  const hooks = new Set<string>()
  for (const file of files(join(SRC, 'features'), 'hooks.ts')) {
    const source = read(file)
    const fns = functions(source)
    // Local helpers (not exported) a hook calls count as part of its body.
    const helpers = [...fns].filter(([, body]) => !body.startsWith('export '))
    for (const [name, body] of fns) {
      if (!/^export function use/.test(body) || OPEN_TO_EVERY_ROLE.has(name)) continue
      const full = [body, ...helpers.filter(([helper]) => body.includes(`${helper}(`)).map(([, b]) => b)].join('\n')
      if (full.includes('useMutation(') && full.includes('useProjectId()')) hooks.add(name)
    }
  }
  return hooks
}

const app = read(join(SRC, 'App.tsx'))

/** Project routes: path → the component and its `staticData.requires`. */
function projectRoutes(): { path: string, component: string, requires?: string }[] {
  return [...app.matchAll(/createRoute\(\{ getParentRoute: \(\) => projectRoute, path: '([^']+)', component: (\w+)(?:, staticData: \{ requires: '([^']+)' \})? \}\)/g)]
    .map(([, path, component, requires]) => ({ path, component, requires }))
}

/** Source files of the route components that declare `requires`. */
function requiresPageFiles(): Set<string> {
  const out = new Set<string>()
  for (const { component, requires } of projectRoutes()) {
    if (!requires) continue
    const imported = new RegExp(`const ${component}\\s*= lazyRouteComponent\\(\\(\\) => import\\('@/([^']+)'\\)\\)`).exec(app)
    if (!imported) throw new Error(`App.tsx: no lazy import for ${component}`)
    out.add(`${imported[1]}.tsx`)
  }
  return out
}

describe('role gates', () => {
  it('reads the project routes from App.tsx', () => {
    // Guards the regexes above: a reformatted App.tsx must not pass silently.
    expect(projectRoutes().length).toBeGreaterThan(20)
    expect(projectMutationHooks().size).toBeGreaterThan(20)
  })

  it('every create/edit project route declares staticData.requires', () => {
    const missing = projectRoutes()
      .filter(route => /(^|\/)(new|edit|rotate|deploy|editor)$/.test(route.path) && !route.requires)
      .map(route => route.path)
    expect(missing).toEqual([])
  })

  it('every component that runs a project mutation or renders CreateButton calls useCan (or is rendered only by ones that do)', () => {
    const hooks = projectMutationHooks()
    const exempt = requiresPageFiles()
    const candidates = [
      ...files(join(SRC, 'pages'), '.tsx').filter(file => !rel(file).startsWith('pages/system/')),
      ...files(join(SRC, 'features'), '.tsx').filter(file => /\/components\//.test(file) || file.endsWith('/columns.tsx')),
    ]
    const gated = (file: string) => exempt.has(rel(file)) || read(file).includes('useCan(')
    // A dialog or form opened only from gated callers is gated by them: every
    // file that renders one of its exported components must be gated, itself
    // or by its own callers (a form inside a dialog inside a gated page).
    const tsx = files(SRC, '.tsx')
    const gatedByCallers = (file: string, seen: Set<string> = new Set()): boolean => {
      if (seen.has(file)) return false
      seen.add(file)
      const names = [...read(file).matchAll(/^export (?:default )?function (\w+)/gm)].map(match => match[1])
      const callers = tsx.filter(other => other !== file && names.some(name => read(other).includes(`<${name}`)))
      return callers.length > 0 && callers.every(caller => gated(caller) || gatedByCallers(caller, seen))
    }
    const offenders: string[] = []
    for (const file of candidates) {
      if (gated(file)) continue
      const source = read(file)
      const used = [...hooks].filter(hook => new RegExp(`\\b${hook}\\(`).test(source))
      const creates = source.includes('<CreateButton')
      if ((used.length > 0 || creates) && !gatedByCallers(file)) {
        offenders.push(`${rel(file)}: ${[...used, ...(creates ? ['<CreateButton'] : [])].join(', ')}`)
      }
    }
    expect(offenders).toEqual([])
  })

  it('reads system_admin and capabilities.authentication only in the auth context', () => {
    // useIsSystemAdmin() is the one owner. The Users pages show and set
    // another user's flag as data.
    const allowed = new Set([
      'features/auth/context.tsx', 'features/auth/types.ts', 'features/access/types.ts',
      'pages/LoginPage.tsx', 'features/access/columns.tsx',
      'features/access/components/UserAccess.tsx', 'features/access/components/UserDetailPanel.tsx', 'pages/system/UserCreatePage.tsx',
    ])
    const offenders = [...files(SRC, '.ts'), ...files(SRC, '.tsx')]
      .filter(file => !file.endsWith('.gen.ts') && !allowed.has(rel(file)))
      .filter(file => /system_admin|capabilities\??\.authentication/.test(read(file)))
      .map(rel)
    expect(offenders).toEqual([])
  })
})
