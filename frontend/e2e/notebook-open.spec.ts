import { expect, test } from '@playwright/test'
import { answerList } from './mock'

const api = '/api/projects/e2e'

// The list row and the detail panel open JupyterLab through one URL builder
// (notebookProxyURL): the browser route the server serves
// (/projects/{p}/notebooks/{name}/proxy/*, base_url /proxy/lab/), not /api.
test('list row and detail panel open the same notebook proxy URL', async ({ page }) => {
  const notebook = {
    project_id: 'e2e', name: 'nb-open', status: 'running', env: '', image: '', reason: '',
    endpoint: 'http://127.0.0.1:9999', work_dir: '', volume_id: '', yaml: 'name: nb-open\n',
    created_at: '2026-12-20T00:00:00Z', updated_at: '2026-12-20T00:00:00Z',
  }
  await page.route(`**${api}/notebooks?*`, route => route.fulfill({
    json: [notebook], headers: { 'X-Total-Count': '1' },
  }))
  await page.route(`**${api}/notebooks/nb-open`, route => route.fulfill({ json: notebook }))

  await page.goto('/ui/projects/e2e/notebooks')
  const expected = '/projects/e2e/notebooks/nb-open/proxy/lab/'
  await expect(page.getByRole('link', { name: 'Open', exact: true })).toHaveAttribute('href', expected)

  // The panel adds a second Open link: the row's and the panel's.
  await page.getByText('nb-open', { exact: true }).first().click()
  await expect(page.getByText('Notebook YAML', { exact: true })).toBeVisible()
  const links = page.getByRole('link', { name: 'Open', exact: true })
  await expect(links).toHaveCount(2)
  for (const link of await links.all()) await expect(link).toHaveAttribute('href', expected)
  // This one has no volume, so there are no files to make a template from.
  await expect(page.getByRole('button', { name: 'New Template' })).toHaveCount(0)
})

test('a notebook opens a new template that runs from its volume', async ({ page }) => {
  const at = '2026-12-20T00:00:00Z'
  const notebook = {
    project_id: 'e2e', name: 'nb-train', status: 'stopped', env: '', image: '', reason: '',
    endpoint: '', work_dir: '/work/nb-train', volume_id: 'vol-1', yaml: 'name: nb-train\n', created_at: at, updated_at: at,
  }
  await page.route(url => url.pathname === `${api}/notebooks`, route => route.fulfill({ json: [notebook], headers: { 'X-Total-Count': '1' } }))
  await page.route(`**${api}/notebooks/nb-train`, route => route.fulfill({ json: notebook }))
  const volume = { id: 'vol-1', project_id: 'e2e', label: 'nb-train files', work_dir: '/work/nb-train', status: 'bound', created_at: at, updated_at: at }
  await page.route(url => url.pathname === `${api}/notebook-volumes`, route => answerList(route, [volume]))
  await page.route(url => url.pathname === `${api}/notebook-volumes/vol-1`, route => route.fulfill({ json: volume }))
  await page.route(`**${api}/notebook-volumes/vol-1/files*`, route => route.fulfill({ json: { state: 'ready', files: ['train.ipynb'] } }))

  await page.goto('/ui/projects/e2e/notebooks')
  await page.getByText('nb-train', { exact: true }).first().click()
  await page.getByRole('button', { name: 'New Template' }).click()
  await expect(page.getByRole('heading', { name: 'New Template', exact: true })).toBeVisible()
  await expect(page.getByText('nb-train files', { exact: true })).toBeVisible()
  await page.getByRole('tab', { name: 'YAML' }).click()
  await expect(page.locator('.cm-content')).toContainText('name: "nb-train"')
})
