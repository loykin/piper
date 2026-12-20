import { expect, test } from '@playwright/test'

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
})
