import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'

const script = 'scripts/review.mjs'
const file = '.working/commit-review.md'
const source = 'internal/execplane/uploads.go'
const reader = 'internal/access/access.go'

function sandbox(t) {
  const cwd = mkdtempSync(join(tmpdir(), 'piper-review-'))
  t.after(() => rmSync(cwd, { recursive: true, force: true }))
  const env = { ...process.env }
  for (const key of Object.keys(env)) if (key.startsWith('GIT_')) delete env[key]
  const opts = { cwd, env, encoding: 'utf8' }
  const git = (...args) => execFileSync('git', args, opts).trim()
  const write = (path, text) => {
    mkdirSync(join(cwd, path, '..'), { recursive: true })
    writeFileSync(join(cwd, path), text)
  }
  const prepare = () => {
    execFileSync(process.execPath, [script, 'prepare', '--replace'], opts)
    return readFileSync(join(cwd, file), 'utf8')
  }
  const commit = (...args) => spawnSync('git', ['commit', '-qm', 'fixture', ...args], opts)
  const blocked = pattern => {
    const result = commit()
    assert.notEqual(result.status, 0)
    assert.match(result.stderr, pattern)
  }
  git('init', '-q')
  git('config', 'user.name', 'Piper review fixture')
  git('config', 'user.email', 'test@example.invalid')
  git('config', 'commit.gpgsign', 'false')
  for (const path of [script, '.githooks/pre-commit', '.gitignore']) cpSync(path, join(cwd, path))
  write(source, 'package execplane\nfunc oldCleanup() {}\n')
  write(reader, 'package access\nfunc copyModel() {}\n')
  git('add', '.')
  git('commit', '-qm', 'base')
  git('config', 'core.hooksPath', '.githooks')
  write(source, 'package execplane\nfunc replaceModel() {}\n')
  git('add', source)
  return { git, write, prepare, commit, blocked }
}

function answered(notes) {
  const evidence = {
    scope: 'Only the cleanup fixture changed. Remote object storage is untested.',
    challenge: 'A stale review after editing => commit rejected => the fixture reported a changed tree',
    owner: 'The upload handler owns the write and its cleanup, not the service reader.',
    simplify: 'Restoring `oldCleanup` would remove a sibling request’s files.',
    impact: 'The existing `copyModel` reader still takes its input from the upload path.',
    storage: 'The test double preserves the other upload on failure. HTTP and S3 were not exercised.',
    boundary: 'Project ownership is checked before dispatch in this scenario.',
  }
  return notes.replace('Decision: hold', 'Decision: ready').replace(/^- (\w+):$/gm, (line, id) => {
    assert.ok(evidence[id], id)
    return line + ' `' + (id === 'impact' ? reader : source) + '` ' + evidence[id]
  })
}

test('real hook blocks omissions, unsupported claims and open findings', t => {
  const { prepare, write, blocked } = sandbox(t)
  blocked(/Missing self-review/)
  const notes = prepare()
  blocked(/scope: give one answer/)
  const ready = answered(notes)
  for (const [from, to, error] of [
    ['Decision: ready', 'Decision: hold', /on hold/],
    ['- owner:', '- missing:', /owner: give/],
    ['commit rejected =>', 'commit rejected', /challenge: scenario/],
    ['`oldCleanup`', '`package execplane`', /simplify: quote/],
    ['`copyModel`', '`inventedCaller`', /impact: quote/],
    ['`' + reader + '` The existing `copyModel`', '`' + source + '` The existing `replaceModel`', /impact: quote/],
    ['- storage: `' + source, '- storage: `.gitignore', /storage: cite/],
    ['Only the cleanup', 'TODO Only the cleanup', /scope: give distinct/],
  ]) {
    write(file, ready.replace(from, to))
    blocked(error)
  }
  write(file, ready.replace(/^- owner:.*$/m, ready.match(/^- scope:.*$/m)[0].replace('scope:', 'owner:')))
  blocked(/owner: give distinct/)
})

test('only reviewed, staged contents commit, including a removal', t => {
  const { prepare, write, blocked, commit, git } = sandbox(t)
  const ready = answered(prepare())
  write(source, 'package execplane\nfunc unstagedFix() {}\n')
  write(file, ready.replace('`oldCleanup`', '`unstagedFix`'))
  blocked(/simplify: quote/)
  write(file, ready)
  const result = commit()
  assert.equal(result.status, 0, result.stderr)
  assert.match(git('show', 'HEAD:' + source), /replaceModel/)
  assert.equal(git('ls-files', '.working'), '')
})

test('review expires on restaging or a different base, explicit human bypass works', t => {
  const { prepare, write, blocked, commit, git } = sandbox(t)
  write(file, answered(prepare()))
  write(source, 'package execplane\nfunc newEdit() {}\n')
  git('add', source)
  blocked(/HEAD or staged content changed/)
  write(file, answered(prepare()))
  const other = git('commit-tree', 'HEAD^{tree}', '-p', 'HEAD', '-m', 'different base')
  git('update-ref', 'HEAD', other)
  blocked(/HEAD or staged content changed/)
  const result = commit('--no-verify')
  assert.equal(result.status, 0, result.stderr)
})

test('moves get both sets of questions and documentation gets a smaller review', t => {
  const { prepare, git, write } = sandbox(t)
  git('mv', source, 'service.md')
  assert.match(prepare(), /- storage:/)
  git('restore', '--staged', '.')
  write('notes.md', 'Workload example')
  git('add', 'notes.md')
  const notes = prepare()
  assert.deepEqual(notes.match(/^- \w+:/gm), ['- scope:', '- challenge:'])
})

test('a repeated conclusion is not a counterexample and commit -a cannot include unreviewed edits', t => {
  const { prepare, write, commit, blocked } = sandbox(t)
  const ready = answered(prepare())
  write(file, ready.replace(/A stale review.*tree/, 'looks good => looks good => looks good'))
  blocked(/challenge: scenario/)
  write(file, ready)
  write(reader, 'package access\nfunc anotherChange() {}\n')
  const result = commit('-a')
  assert.notEqual(result.status, 0)
  assert.match(result.stderr, /HEAD or staged content changed/)
})

test('a change to executable permissions alone can be reviewed', t => {
  const { prepare, write, commit, git } = sandbox(t)
  git('restore', '--source=HEAD', '--staged', '--worktree', source)
  git('update-index', '--chmod=+x', source)
  const ready = answered(prepare()).replace('`oldCleanup`', '`new mode 100755`')
  write(file, ready)
  const result = commit()
  assert.equal(result.status, 0, result.stderr)
})

test('the staged review covers the hook tests themselves and shared Piper paths', t => {
  const { git, write, prepare } = sandbox(t)
  const files = ['scripts/review.test.mjs', 'internal/execplane/service_api.go',
    'internal/runlifecycle/runs.go', 'internal/retention/cleanup.go', 'frontend/src/App.tsx']
  for (const path of files) write(path, 'fixture\n')
  git('add', ...files)
  const notes = prepare()
  for (const area of ['tests', 'workflow', 'runtime', 'boundary', 'runs', 'state', 'ui', 'storage']) {
    assert.ok(notes.includes('- ' + area + ':'), area)
  }
})
