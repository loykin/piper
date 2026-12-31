import { expect, test, type Page } from '@playwright/test'

const rows = (page: Page) => page.locator('[role="row"]').filter({ hasNot: page.getByRole('columnheader') })
const yaml = (name: string, n: number) => `apiVersion: piper/v1
kind: Pipeline
metadata: {name: ${name}}
spec:
  steps:
    - {name: s, run: {command: ["true"]}, params: {n: ${n}}}
`

// 25 templates with one version, and one with 60.
test('lists search, sort and page over all rows, and a link or Back shows the same rows', async ({ page, request }) => {
  const project = `lists-${Date.now()}`
  expect((await request.post('/api/projects', { data: { id: project, name: project } })).ok()).toBeTruthy()
  const base = `/api/projects/${project}`
  const save = async (name: string, n = 1) => {
    const saved = await request.post(`${base}/pipeline-templates`, { data: { yaml: yaml(name, n) } })
    expect(saved.ok(), await saved.text()).toBeTruthy()
    return await saved.json() as { id: string }
  }
  const { id: first } = await save('many')
  for (let n = 2; n <= 60; n++) await save('many', n)
  for (let n = 1; n <= 25; n++) await save(`single-${String(n).padStart(2, '0')}`)
  expect((await request.post(`${base}/pipeline-templates/${first}/deploy`, { data: { cron: '0 3 * * *' } })).ok()).toBeTruthy()

  // The oldest row is on the second page. One row stands for all versions.
  const search = page.getByPlaceholder('Search templates…')
  await page.goto(`/ui/projects/${project}/pipelines`)
  await expect(rows(page)).toHaveCount(20)
  await expect(page.getByText('many', { exact: true })).toHaveCount(0)
  await search.fill('MANY')
  await expect(rows(page)).toHaveCount(1)
  await expect(page).toHaveURL(/search=MANY/)
  await expect(rows(page)).toContainText('60 versions')

  // Its versions have pages of their own.
  await page.getByRole('button', { name: 'Expand detail row' }).click()
  const versions = page.getByRole('group', { name: 'Versions of many' })
  await expect(versions.getByRole('row', { name: /^v60/ })).toBeVisible()
  await versions.getByRole('row', { name: /^v59/ }).click()
  await expect(page.locator('.side-panel-panel')).toContainText('n: 59')
  await page.keyboard.press('Escape')

  // Back keeps the search, and a reload too.
  await page.locator('[data-sidebar="group"]').getByRole('button', { name: 'Runs', exact: true }).click()
  await expect(page).toHaveURL(/\/runs$/)
  await page.goBack()
  await expect(search).toHaveValue('MANY')
  await expect(rows(page).first()).toContainText('60 versions')
  await page.reload()
  await expect(search).toHaveValue('MANY')

  // A header orders all rows, not only those of the page.
  await search.fill('')
  await expect(rows(page)).toHaveCount(20)
  await page.getByRole('columnheader', { name: 'Name' }).click()
  await expect(page).toHaveURL(/sort=name/)
  await expect(rows(page).first()).toContainText('many')
  await expect(rows(page).last()).toContainText('single-19')
  await page.goto(`/ui/projects/${project}/pipelines?sort=name&page=2`)
  await expect(rows(page)).toHaveCount(6)
  await expect(rows(page).last()).toContainText('single-25')
  // A page that is no longer there shows the last one.
  await page.goto(`/ui/projects/${project}/pipelines?page=9`)
  await expect(rows(page)).toHaveCount(6)

  // More rows on a page start at the first one.
  await page.getByRole('combobox').click()
  await page.getByRole('option', { name: '50', exact: true }).click()
  await expect(page).toHaveURL(/size=50$/)
  await expect(rows(page)).toHaveCount(26)

  // A version that is not among the newest 50 can be named and chosen.
  await page.goto(`/ui/projects/${project}/schedules`)
  await expect(page.getByRole('row', { name: /many/ })).toContainText('v1')
  await page.goto(`/ui/projects/${project}/experiments/new`)
  const pipeline = page.getByRole('combobox', { name: 'Pipeline', exact: true })
  await pipeline.click()
  await expect(page.getByText('35 more. Type to find them.')).toBeVisible()
  await page.getByRole('combobox', { name: 'Search pipelines' }).fill('many')
  await expect(page.getByText('10 more. Type to find them.')).toBeVisible()
  await expect(page.getByRole('option')).toHaveCount(50)
})
