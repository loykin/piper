import { expect, test, type Locator, type Page } from '@playwright/test'
import { answerList, mockLatestMetrics } from '../e2e/mock'
import { addMemberViaAPI, admin, createUserViaAPI, signIn, signOut, type Account } from './helpers'

// Role-aware UI (docs/design/role-aware-ui.md): one browser tab signs in as
// admin, then a viewer, then a member of one project. Each lands on their own
// project, sees only their projects, and sees only the actions their role
// allows. The server enforces the roles; this checks the UI follows them.

// Labels of controls that change something. A viewer sees none of them.
const ACTION = /^(New|Create|Deploy|Launch|Upload|Add|Delete|Remove|Stop|Start|Restart|Run|Rerun|Retry|Rotate|Edit|Test|Backfill|Approve|Reject|Cancel|Purge|Attach)\b/

async function actionButtons(scope: Locator): Promise<string[]> {
  const names = await scope.getByRole('button').evaluateAll(buttons =>
    buttons.map(button => (button.getAttribute('aria-label') ?? button.textContent ?? '').trim()))
  return names.filter(name => ACTION.test(name))
}

async function expectReadOnly(page: Page) {
  expect(await actionButtons(page.getByRole('main'))).toEqual([])
}

const pipelineYAML = (name: string) =>
  `apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: ${name}\nspec:\n  steps:\n    - name: hi\n      run:\n        command: [echo, hi]\n`

test('viewer and member see only the actions their project role allows', async ({ page }) => {
  const suffix = Date.now()
  const project = `team-${suffix}`
  const viewer: Account = { username: `viewer-${suffix}`, password: 'viewer-password-1' }
  const member: Account = { username: `member-${suffix}`, password: 'member-password-1' }
  const credential = `cred-${suffix}`
  const template = `tmpl-${suffix}`
  const schedule = `sched-${suffix}`
  const upload = `upload-${suffix}`

  // Admin: one project with one of each cheap resource, two members in it only.
  await signIn(page, admin)
  const api = `/api/projects/${project}`
  const ok = async (res: Awaited<ReturnType<Page['request']['post']>>) => expect(res.ok(), await res.text()).toBeTruthy()
  await ok(await page.request.post('/api/projects', { data: { id: project, name: `Team ${suffix}` } }))
  await createUserViaAPI(page, viewer)
  await createUserViaAPI(page, member)
  await addMemberViaAPI(page, project, viewer.username, 'viewer')
  await addMemberViaAPI(page, project, member.username, 'member')
  await ok(await page.request.post(`${api}/credentials`, { data: { name: credential, kind: 'generic', data: { token: 'x' } } }))
  await ok(await page.request.post(`${api}/pipeline-templates`, { data: { yaml: pipelineYAML(template) } }))
  await ok(await page.request.post(`${api}/schedules`, { data: { name: schedule, type: 'cron', cron: '0 3 * * *', yaml: pipelineYAML(schedule) } }))
  await ok(await page.request.post(`${api}/uploads`, {
    multipart: { name: upload, files: { name: 'model/weights.txt', mimeType: 'text/plain', buffer: Buffer.from('w') } },
  }))
  await ok(await page.request.put(`${api}/experiment-charts/trial`, {
    data: { charts: [{ id: '1', type: 'bars', title: 'My loss', y: ['metric:fit/loss'], layout: { x: 0, y: 0, w: 6, h: 9 } }] },
  }))
  const runRes = await page.request.post(`${api}/runs`, { data: { yaml: pipelineYAML(`run-${suffix}`) } })
  await ok(runRes)
  const { run_id: runId } = await runRes.json() as { run_id: string }

  // A system page keeps the selector on the last project opened.
  await page.goto(`/ui/projects/${project}/credentials`)
  await expect(page.getByText(credential, { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Users', exact: true }).click()
  await expect(page).toHaveURL(/\/ui\/users$/)
  await expect(page.getByText(`${project} (local)`)).toBeVisible()

  // Viewer, same tab: lands on their only project and lists only it.
  await signOut(page, admin)
  await signIn(page, viewer)
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${project}/pipelines$`))
  await expect(page.getByText(`${project} (local)`)).toBeVisible()
  await page.getByText(`${project} (local)`).click()
  await expect(page.getByRole('menuitem')).toHaveCount(1)
  await expect(page.getByRole('menuitem')).toContainText(`Team ${suffix}`)
  await page.keyboard.press('Escape')

  // Arranged charts are readable to a viewer, who gets no control to change them.
  const metricRuns = (url: URL) => url.pathname === `${api}/runs` && url.searchParams.get('experiment') === 'trial'
  await page.route(metricRuns, route => answerList(route, [{ id: 'r1', status: 'success', pipeline_name: 'fit' }]))
  await mockLatestMetrics(page, api, () => ['r1'], () => [{ step_name: 'fit', key: 'loss', value: 1 }])
  await page.goto(`/ui/projects/${project}/experiments/trial/compare`)
  await expect(page.getByRole('region', { name: 'My loss' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Show Default Charts' })).toBeVisible()
  await expectReadOnly(page)

  // Lists are readable; no control that changes something is rendered.
  const pages: { path: string, heading: string, shows?: string }[] = [
    { path: 'pipelines', heading: 'Pipeline Templates', shows: template },
    { path: 'schedules', heading: 'Schedules', shows: schedule },
    { path: 'runs', heading: 'Runs' },
    { path: `runs/${runId}`, heading: `run-${suffix}`, shows: runId },
    { path: 'notebooks', heading: 'Notebooks' },
    { path: 'serving', heading: 'Serving' },
    { path: 'uploads', heading: 'Models', shows: upload },
    { path: 'credentials', heading: 'Credentials', shows: credential },
    { path: 'alert-rules', heading: 'Alert Rules' },
    { path: 'members', heading: 'Project Members', shows: member.username },
    { path: 'integrations/mlflow', heading: 'MLflow Integrations' },
    { path: 'agents', heading: 'Agent Access' },
    { path: 'retention', heading: 'Retention', shows: 'Follow the installation (never)' },
  ]
  for (const { path, heading, shows } of pages) {
    await page.goto(`/ui/projects/${project}/${path}`)
    await expect(page.getByRole('heading', { name: heading }).first()).toBeVisible()
    if (shows) await expect(page.getByText(shows, { exact: true }).first()).toBeVisible()
    await expectReadOnly(page)
  }

  // A row's detail panel has no actions either.
  await page.goto(`/ui/projects/${project}/credentials`)
  await page.getByText(credential, { exact: true }).click()
  await expect(page.locator('.side-panel-panel').getByText(credential).first()).toBeVisible()
  expect(await actionButtons(page.locator('.side-panel-panel'))).toEqual([])

  // A create page by URL, and a project the viewer is not in.
  await page.goto(`/ui/projects/${project}/schedules/new`)
  await expect(page.getByRole('heading', { name: 'Role Required' })).toBeVisible()
  await page.goto('/ui/projects/default/schedules')
  await expect(page.getByRole('heading', { name: 'No Access to This Project' })).toBeVisible()

  // Member, same tab: member actions, no admin ones.
  await page.goto(`/ui/projects/${project}/schedules`)
  await signOut(page, viewer)
  await signIn(page, member)
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${project}/pipelines$`))
  await expect(page.getByRole('button', { name: 'New Template', exact: true })).toBeVisible()
  await page.goto(`/ui/projects/${project}/credentials`)
  await expect(page.getByRole('button', { name: 'New Credential', exact: true })).toBeVisible()
  await page.goto(`/ui/projects/${project}/members`)
  await expect(page.getByText(viewer.username, { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Add Member', exact: true })).toHaveCount(0)
  await page.goto(`/ui/projects/${project}/integrations/mlflow`)
  await expect(page.getByRole('heading', { name: 'MLflow Integrations' }).first()).toBeVisible()
  await expect(page.getByRole('button', { name: 'New MLflow Integration', exact: true })).toHaveCount(0)
  for (const adminPage of ['members/new', 'files', 'files/uploads']) {
    await page.goto(`/ui/projects/${project}/${adminPage}`)
    await expect(page.getByRole('heading', { name: 'Role Required' })).toBeVisible()
  }
  await expect(page.getByRole('button', { name: 'Models', exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Files', exact: true })).toHaveCount(0)
})

// The UI's view of access (the project list's roles) is cached; a 403 or 404
// from the server refetches it (features/projects/staleAccess.ts). Every step
// stays in one tab with client-side navigation: a reload would refetch
// anyway and hide a stale view.
test('a role change, removal or project deletion shows in the open tab', async ({ page, request }) => {
  const suffix = Date.now()
  const project = `stale-${suffix}`
  const other = `other-${suffix}`
  const member: Account = { username: `stale-member-${suffix}`, password: 'member-password-1' }
  const credential = `cred-${suffix}`
  const ok = async (res: Awaited<ReturnType<Page['request']['post']>>) => expect(res.ok(), await res.text()).toBeTruthy()

  // Admin, in the page: two projects, one member in both, one credential.
  await signIn(page, admin)
  await ok(await page.request.post('/api/projects', { data: { id: project, name: `Stale ${suffix}` } }))
  await ok(await page.request.post('/api/projects', { data: { id: other, name: `Other ${suffix}` } }))
  const memberId = await createUserViaAPI(page, member)
  await addMemberViaAPI(page, project, member.username, 'member')
  await addMemberViaAPI(page, other, member.username, 'member')
  await ok(await page.request.post(`/api/projects/${project}/credentials`, { data: { name: credential, kind: 'generic', data: { token: 'x' } } }))
  await signOut(page, admin)

  // Admin, from now on through its own API session; the member uses the tab.
  await ok(await request.post('/api/auth/login', { data: admin }))
  await signIn(page, member)
  await page.goto(`/ui/projects/${project}/credentials`)
  await expect(page.getByRole('button', { name: 'New Credential', exact: true })).toBeVisible()
  // Sidebar items are buttons that navigate in the app (no reload).
  const sidebar = page.locator('[data-sidebar="content"]')

  // Demoted to viewer: the next action the server refuses (403) refetches
  // the role, and every write control goes away.
  await ok(await request.patch(`/api/projects/${project}/members/${memberId}`, { data: { role: 'viewer' } }))
  await page.getByText(credential, { exact: true }).click()
  await page.locator('.side-panel-panel').getByRole('button', { name: 'Disable', exact: true }).click()
  await expect(page.getByRole('button', { name: 'New Credential', exact: true })).toHaveCount(0)
  expect(await actionButtons(page.getByRole('main'))).toEqual([])

  // Removed: the next page's reads answer 403, and the page becomes the
  // no-access notice.
  await ok(await request.delete(`/api/projects/${project}/members/${memberId}`))
  await sidebar.getByRole('button', { name: 'Runs', exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${project}/runs$`))
  await expect(page.getByRole('heading', { name: 'No Access to This Project' })).toBeVisible()
  await page.getByRole('link', { name: 'Go to Your Projects' }).click()
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${other}/pipelines$`))

  // The open project deleted: the next page's reads answer 404, and the page
  // becomes the notice rather than a page of errors.
  await ok(await request.delete(`/api/projects/${other}`))
  await sidebar.getByRole('button', { name: 'Credentials', exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${other}/credentials$`))
  await expect(page.getByRole('heading', { name: 'No Access to This Project' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Retry' })).toHaveCount(0)

  // System pages by URL: a non-admin gets the notice, not the page's actions.
  await page.goto('/ui/users')
  await expect(page.getByRole('heading', { name: 'System Admin Required' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'New User' })).toHaveCount(0)
})

test('signing out in one tab leads the other to the login page', async ({ page, context }) => {
  await signIn(page, admin)
  const other = await context.newPage()
  await other.goto('/ui/projects/default/runs')
  await expect(other.getByRole('heading', { name: 'Runs' }).first()).toBeVisible()
  await signOut(page, admin)
  await other.getByRole('button', { name: 'Credentials', exact: true }).click()
  await expect(other.getByRole('heading', { name: 'Sign in to piper' })).toBeVisible()
})

test('a link opened while signed out opens after sign-in, and not for the next user', async ({ page }) => {
  await page.goto('/ui/projects/default/experiments?name=a%26b')
  await expect(page.getByRole('heading', { name: 'Sign in to piper' })).toBeVisible()
  await signIn(page, admin)
  await expect(page).toHaveURL(/\/ui\/projects\/default\/experiments\?name=a%26b$/)
  await expect(page.getByRole('heading', { name: 'Experiments' }).first()).toBeVisible()

  await signOut(page, admin)
  await expect(page).toHaveURL(/\/ui\/login$/)
  await signIn(page, admin)
  await expect(page).toHaveURL(/\/ui\/projects\/[^/]+\/pipelines$/)

  await page.context().clearCookies()
  await page.goto(`/ui/login?next=${encodeURIComponent('//example.com/ui/projects/default/runs')}`)
  await signIn(page, admin)
  await expect(page).toHaveURL(/\/ui\/projects\/[^/]+\/pipelines$/)
})
