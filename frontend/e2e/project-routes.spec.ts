import { expect, test } from '@playwright/test'

const backend = 'http://127.0.0.1:18080'
const projectID = 'e2e'
const projectBase = `/api/projects/${projectID}`
const uiBase = `/ui/projects/${projectID}`

const routeYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: frontend-route-check
spec:
  steps:
    - name: hello
      run:
        command: ["sh", "-c", "echo route-check"]
`

test.use({ permissions: ['clipboard-read', 'clipboard-write'] })

test('project run and schedule detail routes are directly reachable', async ({ page }) => {
  const runResponse = await page.request.post(`${backend}${projectBase}/runs`, {
    data: { yaml: routeYAML },
  })
  expect(runResponse.ok()).toBeTruthy()
  const runBody = await runResponse.json() as { run_id: string }

  await page.goto(`${uiBase}/runs/${runBody.run_id}`)
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${projectID}/runs/${runBody.run_id}$`))
  // Titled by its pipeline; the id is in the crumb and, copyable, below.
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('frontend-route-check')
  await expect(page.locator('[data-slot="breadcrumb-page"]')).toHaveText(runBody.run_id)
  await page.getByRole('button', { name: 'Copy ID' }).click()
  expect(await page.evaluate('navigator.clipboard.readText()')).toBe(runBody.run_id)

  await page.goto(`${uiBase}/runs`)
  await page.getByText(runBody.run_id.slice(0, 8)).first().click()
  const panel = page.locator('.side-panel-panel')
  await expect(panel.getByRole('heading', { name: 'frontend-route-check' })).toBeVisible()
  await expect(panel.getByText(runBody.run_id, { exact: true })).toBeVisible()

  const scheduleResponse = await page.request.post(`${backend}${projectBase}/schedules`, {
    data: {
      name: 'frontend-route-check',
      yaml: routeYAML,
      type: 'cron',
      cron: '0 2 * * *',
    },
  })
  expect(scheduleResponse.ok()).toBeTruthy()
  const scheduleBody = await scheduleResponse.json() as { schedule_id: string }

  await page.goto(`${uiBase}/schedules/${scheduleBody.schedule_id}`)
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${projectID}/schedules/${scheduleBody.schedule_id}$`))
  await expect(page.getByRole('heading', { name: 'frontend-route-check' })).toBeVisible()
})

test('choosing another project stays on the same page', async ({ page, request }) => {
  const other = `other-${Date.now()}`
  expect((await request.post(`${backend}/api/projects`, { data: { id: other, name: other } })).ok()).toBeTruthy()
  for (const section of ['notebooks', 'runs', 'files']) {
    await page.goto(`${uiBase}/${section}`)
    await page.getByRole('button', { name: `${projectID} (local)` }).click()
    await page.getByRole('menuitem', { name: other }).click()
    await expect(page).toHaveURL(new RegExp(`/ui/projects/${other}/${section}$`))
  }
})

test('unknown project route is a 404 with a way back to the project', async ({ page }) => {
  await page.goto(`${uiBase}/missing/route`)
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${projectID}/missing/route$`))
  await expect(page.getByRole('heading', { name: 'Page Not Found' })).toBeVisible()
  await page.getByRole('link', { name: 'Go Back' }).click()
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${projectID}/pipelines$`))
})

test('a page the server does not offer shows a notice and calls no API it lacks', async ({ page }) => {
  // This suite's server runs without user accounts (trusted mode), so it
  // registers no user or member API; the sidebar hides both pages.
  const notFound: string[] = []
  page.on('response', response => {
    if (response.status() === 404 && response.url().includes('/api/')) notFound.push(response.url())
  })
  for (const path of [`${uiBase}/members`, '/ui/users']) {
    await page.goto(path)
    await expect(page.getByRole('heading', { name: 'Not Available on This Server' })).toBeVisible()
    await expect(page.getByRole('button', { name: /^(Add Member|New User)$/ })).toHaveCount(0)
  }
  expect(notFound).toEqual([])
})

test('a server without login still offers dark mode, and keeps it', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await page.goto('/ui/projects/e2e/runs')
  const toggle = page.getByRole('button', { name: 'Dark Mode' })
  await expect(toggle).toHaveAttribute('aria-pressed', 'false')
  await toggle.click()
  await expect(page.locator('html')).toHaveClass(/dark/)
  await page.reload()
  await expect(toggle).toHaveAttribute('aria-pressed', 'true')
  await expect(page.locator('html')).toHaveClass(/dark/)
})
