import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { generateProjectRoles, OUTPUT_PATH, SPEC_PATH } from '../scripts/gen-project-roles.mjs'

describe('projectRoles.gen.ts', () => {
  it('matches the x-piper-role of every project operation in openapi.yaml (run `pnpm gen:api`)', () => {
    expect(readFileSync(OUTPUT_PATH, 'utf8')).toBe(generateProjectRoles(readFileSync(SPEC_PATH, 'utf8')))
  })

  it('rejects a project operation without a role', () => {
    const spec = 'paths:\n  /api/projects/{project_id}/runs:\n    get:\n      responses: {}\n'
    expect(() => generateProjectRoles(spec)).toThrow('GET /runs')
  })

  it('includes the browser routes as ANY <path below the project>', () => {
    const spec = 'x-piper-browser-routes:\n  - path: /projects/{project_id}/notebooks/{name}/proxy/{path}\n    role: member\n  - path: /api/projects/{project_id}/mcp\n    role: viewer\n'
    const out = generateProjectRoles(spec)
    expect(out).toContain("'ANY /notebooks/{name}/proxy/{path}': 'member',")
    expect(out).toContain("'ANY /mcp': 'viewer',")
    expect(() => generateProjectRoles('x-piper-browser-routes:\n  - path: /projects/{project_id}/x\n')).toThrow('ANY /x')
  })
})
