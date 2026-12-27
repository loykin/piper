import { expect, test, type Page } from '@playwright/test'

// The service and notebook panels show the log of what they describe, read
// from the resource's own address.

const api = '/api/projects/e2e'
const at = '2026-12-20T00:00:00Z'

/** Serves `resource` in its list and by name, and `lines` as its whole log. */
async function serve(page: Page, path: string, resource: { name: string, [field: string]: unknown }, lines: string[]) {
  await page.route(new RegExp(`${api}/${path}(\\?.*)?$`), route => route.fulfill({
    json: [resource], headers: { 'X-Total-Count': '1' },
  }))
  await page.route(`**${api}/${path}/${resource.name}`, route => route.fulfill({ json: resource }))
  const frames = lines.map((line, i) => `id: c${i}\ndata: ${JSON.stringify({ stream: 'combined', line })}\n\n`)
  await page.route(`**${api}/${path}/${resource.name}/logs/stream`, route => route.fulfill({
    contentType: 'text/event-stream', body: `${frames.join('')}event: done\ndata: {"status":"running"}\n\n`,
  }))
}

/** The log's controls stay inside the panel, which is narrower than a page. */
async function expectToolbarFits(page: Page) {
  const toolbar = page.getByPlaceholder('Search logs').locator('xpath=ancestor::div[contains(@class, "flex-wrap")][1]')
  expect(await toolbar.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
  const box = (await toolbar.boundingBox())!
  expect(box.x + box.width).toBeLessThanOrEqual(page.viewportSize()!.width)
}

test('the service panel shows the log of the service', async ({ page }) => {
  await serve(page, 'services', {
    name: 'log-model', project_id: 'e2e', status: 'running', reason: '', endpoint: 'http://127.0.0.1:9911', artifact: 'upload:m',
    run_id: '', namespace: '', pid: 0, yaml: 'kind: ModelService\n', created_at: at, updated_at: at,
  }, ['model loaded', 'POST /predict 200'])

  await page.goto('/ui/projects/e2e/serving')
  await page.getByText('log-model', { exact: true }).first().click()
  await expect(page.getByText('Logs', { exact: true })).toBeVisible()
  await expect(page.getByText('model loaded', { exact: true })).toBeVisible()
  await expectToolbarFits(page)

  await page.getByPlaceholder('Search logs').fill('predict')
  await expect(page.getByText('POST /predict 200', { exact: true })).toBeVisible()
  await expect(page.getByText('model loaded', { exact: true })).toHaveCount(0)
})

test('the notebook panel shows the log of the server', async ({ page }) => {
  await serve(page, 'notebooks', {
    name: 'log-nb', project_id: 'e2e', status: 'running', env: '', image: '', reason: '', endpoint: 'http://127.0.0.1:9999',
    work_dir: '', volume_id: '', yaml: 'name: log-nb\n', created_at: at, updated_at: at,
  }, ['Jupyter Server is running'])

  await page.goto('/ui/projects/e2e/notebooks')
  await page.getByText('log-nb', { exact: true }).first().click()
  await expect(page.getByText('Jupyter Server is running', { exact: true })).toBeVisible()
  await expectToolbarFits(page)
})

test('a stored log takes the place of the lines read live', async ({ page }) => {
  await serve(page, 'services', {
    name: 'reset-model', project_id: 'e2e', status: 'stopped', reason: '', endpoint: '', artifact: 'upload:m',
    run_id: '', namespace: '', pid: 0, yaml: 'kind: ModelService\n', created_at: at, updated_at: at,
  }, [])
  const frame = (line: string) => `id: c\ndata: ${JSON.stringify({ stream: 'stdout', line })}\n\n`
  await page.route(`**${api}/services/reset-model/logs/stream`, route => route.fulfill({
    contentType: 'text/event-stream',
    body: `${frame('read live')}event: reset\ndata: {}\n\n${frame('stored line')}event: done\ndata: {"status":"stopped"}\n\n`,
  }))

  await page.goto('/ui/projects/e2e/serving')
  await page.getByText('reset-model', { exact: true }).first().click()
  await expect(page.getByText('stored line', { exact: true })).toBeVisible()
  await expect(page.getByText('read live', { exact: true })).toHaveCount(0)
})
