// A reviewer supplies the reasoning. Git binds it to the exact proposed commit.
import { execFileSync, spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'

const file = '.working/commit-review.md'
const git = (...args) => execFileSync('git', ['--literal-pathspecs', ...args], {
  encoding: 'utf8', maxBuffer: 32 * 1024 * 1024,
})
const diff = (...args) => git('diff', '--cached', '--no-renames', '--no-ext-diff', '--no-textconv', ...args)
const snapshot = () => ({
  base: git('rev-parse', '--revs-only', 'HEAD').trim() || 'unborn',
  tree: git('write-tree').trim(),
})

// Both sides of moves count. Paths select questions, never a pass or fail verdict.
const areas = [
  ['storage', /^(internal\/(access|artifact|objectkey|projectfiles|storage|upload|execplane\/(uploads?|artifacts?|files))(?:[./_]|$)|frontend\/src\/features\/(files|uploads)\/)/,
    'Overlap two writers and fail one. What survives in the store and the next reader’s copy? Compare file, S3 and HTTP behavior and list cost.'],
  ['runtime', /^internal\/(hostserver|docker|k8sruntime|directruntime|notebook|serving|folderserver|process|execplane\/(runtime_composition|service|serving|notebook))(?:[./_]|$)/,
    'Trace stop during start, loss of contact and restart. Which workload still exists, who owns its name and when is capacity released? Compare runtimes.'],
  ['runs', /^internal\/(pipeline|pipelinedispatch|queue|runlifecycle|runrequest|scheduler?|template|proto|agentpb)\//,
    'Follow a retry or cancellation through dispatch, outputs and final status. What happens to parallel steps and repeated requests?'],
  ['boundary', /^(internal\/(app|auth|controlplane|execplane|security|mcp|project|projectclient|federation|member\w+|tunnelproxy|credential|redact|outbound)\/|docs\/reference\/openapi\.yaml)/,
    'Trace a request directly and through Home and Member. Check a second project, a lower role and what credentials or errors cross the boundary.'],
  ['state', /^internal\/(store|metricstore|statsstore|history|retention|projectcleanup|rundelete|workloadlog)\//,
    'What survives restart, a partial write or interrupted deletion? Check the next reader and data that must remain across affected backends.'],
  ['ui', /^(frontend\/|internal\/ui\/|docs\/reference\/openapi\.yaml)/,
    'Trace a value through form, YAML, API and reopening. Check a partial edit, another consumer and what the embedded UI actually shows.'],
  ['tests', /(_test\.go$|\.(test|spec)\.[cm]?[jt]sx?$|^test\/|\/testutil\/)/,
    'Which broken implementation could still pass? Identify the assertion or experiment that distinguishes it from the intended behavior.'],
  ['workflow', /^(scripts\/|\.githooks\/|\.github\/|Makefile$|AGENTS\.md$|CLAUDE\.md$|docs\/playbooks\/workflow\.md$)/,
    'Exercise the entry point with missing or stale inputs and a normal change. Who else runs it and what can it inadvertently block?'],
]

function questions(paths) {
  const result = new Map([
    ['scope', 'Compare the original request with the diff. What was missed on the first pass, excluded or left unverified?'],
    ['challenge', 'Try to disprove your solution. Write a concrete scenario => prediction => observation, including the experiment or trace.'],
  ])
  if (paths.some(p => !p.endsWith('.md') && !p.startsWith('docs/images/'))) {
    result.set('owner', 'Trace the first wrong decision to its owner and existing source of truth. Why fix it there rather than in a caller?')
    result.set('simplify', 'Quote a `fragment` of an added or deleted line (or Git metadata for a non-text change). What breaks if you remove the addition or restore the deletion? Check for redundant state, retries or special cases.')
    result.set('impact', 'Find an unchanged caller or neighbor beyond the edited logic. Quote a surviving `symbol` and compare its behavior before and after, including failure or cleanup.')
  }
  for (const [id, pattern, question] of areas) {
    if (paths.some(p => pattern.test(p))) result.set(id, question)
  }
  return result
}

function prepare(header, fields, paths, replace) {
  if (existsSync(file) && !replace) throw Error('Review the existing notes first. Use prepare --replace to discard them.')
  const lines = [header, '', 'Read docs/playbooks/workflow.md. Start each answer with `repo/path` and give evidence in one line.']
  for (const [id, question] of fields) {
    lines.push('', question)
    const area = areas.find(([key]) => key === id)
    if (area) lines.push('Inspect ' + paths.filter(p => area[1].test(p)).slice(0, 3).map(p => JSON.stringify(p)).join(', '))
    lines.push('- ' + id + ':')
  }
  lines.push('', 'Resolve findings, repeat the review, then change hold to ready.', 'Decision: hold')
  mkdirSync('.working', { recursive: true })
  writeFileSync(file, lines.join('\n') + '\n')
  console.log('Read git diff --cached and record your second pass in ' + file)
}

function contains(path, fragment, source) {
  return spawnSync('git', ['--literal-pathspecs', 'grep', '-Fq', '-e', fragment, source, '--', path]).status === 0
}

function changedFragment(path, fragment) {
  const patch = diff('--no-color', '-U0', '--', path)
  const hunks = patch.indexOf('\n@@')
  if (hunks < 0) {
    return patch.split('\n').some(line => /^(Binary files|(?:new|old|deleted)( file)? mode) /.test(line) && line.includes(fragment))
  }
  return patch.slice(hunks).split('\n').some(line => /^[+-]/.test(line) && line.slice(1).includes(fragment))
}

const normalize = s => s.toLowerCase().replace(/[^\p{L}\p{N}]/gu, '')

function verify(header, fields, paths, base) {
  if (!existsSync(file)) throw Error('Missing self-review. Run node scripts/review.mjs prepare')
  const notes = readFileSync(file, 'utf8').replaceAll('\r\n', '\n')
  if (!notes.startsWith(header + '\n')) throw Error('HEAD or staged content changed. Re-read the diff and run node scripts/review.mjs prepare --replace')
  const lines = notes.split('\n')
  const tracked = new Set(git('ls-files', '-z').split('\0').filter(Boolean))
  const answers = new Set()
  const issues = []
  for (const id of fields.keys()) {
    const prefix = '- ' + id + ':'
    const rows = lines.filter(line => line.startsWith(prefix))
    const match = /^\s*`([^`]+)`\s+(.+)$/.exec(rows[0]?.slice(prefix.length) ?? '')
    if (rows.length !== 1 || !match) {
      issues.push(id + ': give one answer beginning with `repo/path`')
      continue
    }
    const [, path, detail] = match
    const changed = paths.includes(path)
    const area = areas.find(([key]) => key === id)
    if ((!changed && !tracked.has(path)) || (id === 'scope' && !changed) || (area && !area[1].test(path))) {
      issues.push(id + ': cite an actual file in scope')
    }
    const normalized = normalize(detail)
    if (normalized.length < 12 || answers.has(normalized) || /^(todo|tbd|n\/?a|lgtm)\b/i.test(detail)) {
      issues.push(id + ': give distinct evidence instead of a placeholder')
    }
    answers.add(normalized)
    if (id === 'challenge') {
      const parts = detail.split('=>').map(normalize)
      if (parts.length !== 3 || parts.includes('') || new Set(parts).size !== 3) issues.push('challenge: scenario => prediction => observation')
    }
    const fragment = /`([^`]+)`/.exec(detail)?.[1].trim()
    if (id === 'simplify' && (!changed || !fragment || !changedFragment(path, fragment))) {
      issues.push('simplify: quote code added or removed in the staged diff')
    }
    if (id === 'impact' && (!fragment || !contains(path, fragment, '--cached') ||
        (changed && base !== 'unborn' && !contains(path, fragment, 'HEAD')))) {
      issues.push('impact: quote a caller or neighbor present before and after the change')
    }
  }
  const decisions = lines.filter(line => line.startsWith('Decision:'))
  if (decisions.length !== 1 || decisions[0].trim() !== 'Decision: ready') issues.push('Review is on hold. Resolve open findings before marking ready.')
  if (issues.length) throw Error(file + '\n' + issues.join('\n'))
}

function main([action, ...args]) {
  if (action === 'guides') {
    for (const [id, question] of questions(args)) console.log(id + ': ' + question)
    return
  }
  if (!['prepare', 'verify'].includes(action)) throw Error('Use guides <paths>, prepare [--replace] or verify')
  const { base, tree } = snapshot()
  const paths = diff('--name-only', '-z').split('\0').filter(Boolean)
  if (!paths.length) throw Error('Stage the intended changes first.')
  if (paths.some(p => p.startsWith('.working/'))) throw Error('Unstage private .working notes.')
  const header = 'base: ' + base + '\ntree: ' + tree
  const fields = questions(paths)
  if (action === 'prepare') return prepare(header, fields, paths, args[0] === '--replace')
  verify(header, fields, paths, base)
  const end = snapshot()
  if (base !== end.base || tree !== end.tree) throw Error('Snapshot changed during review. Review again.')
  console.log('Piper review evidence verified for the staged snapshot.')
}

try {
  main(process.argv.slice(2))
} catch (error) {
  console.error('Piper review blocked. ' + error.message)
  console.error('Read docs/playbooks/workflow.md. Recheck ownership, side effects, simpler alternatives and a counterexample. Agents must not bypass verification without explicit user approval.')
  process.exitCode = 1
}
