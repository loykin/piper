import { readFileSync } from 'node:fs'
import { expect, test } from '@playwright/test'

// Table-driven checks of the page-level rules in docs/playbooks/frontend/
// ("Resource UI Rules"), clicked through the real UI.

const backend = 'http://127.0.0.1:18080'
const projectID = 'e2e'
const uiBase = `/ui/projects/${projectID}`

// The list's create button, the create page's title and last breadcrumb, and
// the submit button all come from createCopy(noun, verb) — they used to name
// the same flow four different ways ("Deploy Service" / "New Service" /
// "Deploy" / "Deploy").
const createFlows = [
  { list: 'credentials', action: 'New Credential', submit: 'Create Credential' },
  { list: 'alert-rules', action: 'New Alert Rule', submit: 'Create Alert Rule' },
  { list: 'schedules', action: 'New Schedule', submit: 'Create Schedule' },
  { list: 'experiments', action: 'New Sweep', submit: 'Create Sweep' },
  { list: 'serving', action: 'Deploy Service', submit: 'Deploy Service' },
  { list: 'tensorboards', action: 'Start TensorBoard', submit: 'Start TensorBoard' },
  { list: 'notebooks', action: 'Launch Notebook', submit: 'Launch Notebook' },
  { list: 'integrations/mlflow', action: 'New MLflow Integration', submit: 'Create MLflow Integration' },
]

for (const flow of createFlows) {
  test(`create flow "${flow.action}" is named the same everywhere`, async ({ page }) => {
    await page.goto(`${uiBase}/${flow.list}`)
    await page.getByRole('button', { name: flow.action, exact: true }).click()
    await expect(page.getByRole('heading', { name: flow.action, exact: true })).toBeVisible()
    await expect(page.locator('[data-slot="breadcrumb-page"]')).toHaveText(flow.action)
    await expect(page.getByRole('button', { name: flow.submit, exact: true })).toBeVisible()
  })
}

// Only a 404 reads as "not found"; the page keeps its breadcrumbs so the
// user can go back. (A 500 used to say "doesn't exist or may have been
// deleted" too.)
const missing = [
  { path: 'runs/no-such-run', title: 'Run Not Found', back: 'Runs' },
  { path: 'schedules/no-such-schedule', title: 'Schedule Not Found', back: 'Schedules' },
  { path: 'credentials/no-such-credential/rotate', title: 'Credential Not Found', back: 'Credentials' },
]

for (const m of missing) {
  test(`missing resource at ${m.path} shows "${m.title}" with a way back`, async ({ page }) => {
    await page.goto(`${uiBase}/${m.path}`)
    await expect(page.getByRole('heading', { name: m.title })).toBeVisible()
    await expect(page.getByRole('link', { name: m.back })).toBeVisible()
  })
}

// FormActions' own status line is muted text; a failed submit rendered there
// looked like a neutral note. FormSubmitBar shows it in the destructive color.
test('a failed form submit shows its error in the destructive color', async ({ page, request }) => {
  const name = `dup-cred-${Date.now()}`
  const created = await request.post(`${backend}/api/projects/${projectID}/credentials`, {
    data: { name, kind: 'generic', data: { k: 'v' } },
  })
  expect(created.ok()).toBeTruthy()

  await page.goto(`${uiBase}/credentials/new`)
  await page.locator('#credential-name').fill(name)
  await page.getByPlaceholder('api_key').first().fill('k')
  await page.getByRole('button', { name: 'Create Credential', exact: true }).click()

  const status = page.getByRole('status').locator('.text-destructive')
  await expect(status).toBeVisible()
  await expect(status).not.toBeEmpty()
})

// Every page has one place in the sidebar: the project's files are in Data,
// and a page's breadcrumbs start with its sidebar group.
const groupedPages = [
  { group: 'Service', item: 'Models', path: 'uploads', title: 'Models' },
  { group: 'Data', item: 'Files', path: 'files', title: 'Files' },
  { group: 'Data', item: 'Notebook Volumes', path: 'notebook-volumes', title: 'Notebook Volumes' },
  { group: 'Data', item: 'Retention', path: 'retention', title: 'Retention' },
]

for (const d of groupedPages) {
  test(`${d.item} is reachable from the ${d.group} group of the sidebar`, async ({ page }) => {
    await page.goto(`${uiBase}/schedules`)
    const group = page.locator('[data-sidebar="group"]').filter({ hasText: new RegExp(`^${d.group}`) })
    await group.getByRole('button', { name: d.item, exact: true }).click()
    await expect(page).toHaveURL(new RegExp(`${uiBase}/${d.path}$`))
    await expect(page.getByRole('heading', { name: d.title, exact: true })).toBeVisible()
    await expect(page.locator('[data-slot="breadcrumb-list"]')).toContainText(d.group)
  })
}

// Removed paths are not redirected (ADR 0008): an unknown path, project
// scoped or not, is a 404.
for (const path of ['/ui/schedules', `${uiBase}/notebooks/create`, `${uiBase}/storage`]) {
  test(`removed path ${path} is a 404`, async ({ page }) => {
    await page.goto(path)
    await expect(page.getByRole('heading', { name: 'Page Not Found' })).toBeVisible()
    await expect(page).toHaveURL(new RegExp(`${path}$`))
  })
}

// A page's breadcrumbs start with its sidebar group and item, as the
// sidebar shows them (PageCrumbs derives both from nav.ts). Every routed
// page in App.tsx is visited, with an unknown id where the path takes one;
// a not-found page keeps its breadcrumbs. Project creation has no sidebar
// item.
const appSource = readFileSync(new URL('../src/App.tsx', import.meta.url), 'utf8')
function routes(parent: string): string[] {
  const re = new RegExp(`getParentRoute: \\(\\) => ${parent}, path: '([^']+)'`, 'g')
  return [...appSource.matchAll(re)].map(m => m[1].replace(/\$[a-z_]+/g, 'no-such-id')).filter(path => path !== '$' && path !== '/')
}
const crumbPages = [
  ...routes('projectRoute').map(path => `${uiBase}/${path}`),
  ...routes('systemRoute').filter(path => path !== 'projects/new').map(path => `/ui/${path}`),
]

test('every page has routes to check breadcrumbs on', () => {
  expect(crumbPages.length).toBeGreaterThan(30)
})

for (const path of crumbPages) {
  test(`breadcrumbs of ${path} start with its sidebar group and item`, async ({ page }) => {
    // Offer every capability so every page has its sidebar item.
    await page.route('**/api/capabilities', async route => {
      const response = await route.fetch()
      return route.fulfill({ response, json: { ...(await response.json()), user_directory: true, project_member_management: true, federation: true, agent_tokens: true } })
    })
    await page.goto(path)
    const active = page.locator('[data-sidebar="menu-button"][data-active]')
    await expect(active).toHaveCount(1)
    const group = page.locator('[data-sidebar="group"]').filter({ has: active }).locator('[data-slot="sidebar-group-label"]')
    const crumbs = page.locator('[data-slot="breadcrumb-list"] > [data-slot="breadcrumb-item"]')
    await expect(crumbs.first()).toBeVisible()
    await expect(crumbs.nth(0)).toHaveText((await group.innerText()).trim())
    await expect(crumbs.nth(1)).toHaveText((await active.innerText()).trim())
    const groupLabels = (await page.locator('[data-slot="sidebar-group-label"]').allInnerTexts()).map(t => t.trim())
    for (const rest of (await crumbs.allInnerTexts()).slice(1)) expect(groupLabels).not.toContain(rest.trim())
  })
}

