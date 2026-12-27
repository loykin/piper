import { expect, test, type Page } from '@playwright/test'

// An agent's execution shows its cells: the code it would run above Approve,
// and once it ended what that produced. The rows are mocked: no Jupyter server
// runs here, and the server side (what is read, what is refused) is tested in
// internal/notebook/execution.

const api = '/api/projects/e2e/notebook-executions'

function execution(kind: 'cell' | 'notebook', status = 'awaiting_approval') {
  return {
    id: 'exec-1', project_id: 'e2e', notebook_name: 'lab', notebook_path: 'train.ipynb', kind,
    status, current_cell: 0, total_cells: 1,
    queued_at: '2026-12-05T00:00:00Z', updated_at: '2026-12-05T00:00:00Z',
  }
}

async function open(page: Page, kind: 'cell' | 'notebook', cells: { status?: number; json: unknown }, status?: string) {
  const row = execution(kind, status)
  await page.route(new RegExp(`${api}(\\?.*)?$`), route => route.fulfill({ json: [row], headers: { 'X-Total-Count': '1' } }))
  await page.route(`**${api}/exec-1`, route => route.fulfill({ json: row }))
  await page.route(`**${api}/exec-1/cells`, route => route.fulfill(cells))
  await page.goto('/ui/projects/e2e/agents')
  await page.getByText('train.ipynb').first().click()
  return page.locator('.side-panel-panel')
}

test('a cell shows its code and the cell it replaces above Approve', async ({ page }) => {
  const panel = await open(page, 'cell', { json: { edit_mode: 'replace', cells: [{ index: 2, id: 'c3', source: 'import os\nprint(os.getcwd())' }] } })
  await expect(panel.getByText('Replace cell 3')).toBeVisible()
  const code = panel.locator('pre')
  await expect(code).toHaveText('import os\nprint(os.getcwd())')
  const approve = panel.getByRole('button', { name: 'Approve', exact: true })
  await expect(approve).toBeEnabled()
  expect((await code.boundingBox())!.y).toBeLessThan((await approve.boundingBox())!.y)
})

test('a notebook shows every code cell', async ({ page }) => {
  const panel = await open(page, 'notebook', { json: { cells: [
    { index: 1, id: 'a', source: 'x = 1' }, { index: 3, id: 'b', source: 'print(x)' },
  ] } })
  await expect(panel.getByText('Whole notebook')).toBeVisible()
  await expect(panel.locator('pre')).toHaveText(['x = 1', 'print(x)'])
})

test('code that cannot be shown says why and cannot be approved, only denied', async ({ page }) => {
  const panel = await open(page, 'cell', { status: 503, json: { error: 'notebook "lab" is not running' } })
  await expect(panel.getByText(/The cells cannot be shown/)).toBeVisible()
  await expect(panel.getByText(/notebook "lab" is not running/)).toBeVisible()
  await expect(panel.getByRole('button', { name: 'Approve', exact: true })).toBeDisabled()
  await expect(panel.getByRole('button', { name: 'Deny', exact: true })).toBeEnabled()
})

test('an ended execution shows what each cell produced, and nothing to approve', async ({ page }) => {
  const pixel = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='
  const panel = await open(page, 'notebook', { json: { cells: [
    { index: 0, id: 'a', source: 'print("hi")', outputs: [{ output_type: 'stream', name: 'stdout', text: ['hi\n', 'there\n'] }] },
    { index: 1, id: 'b', source: 'plot()', outputs: [{ output_type: 'display_data', data: { 'image/png': pixel, 'text/plain': '<Figure>' } }] },
    { index: 2, id: 'c', source: 'boom()', outputs: [{ output_type: 'error', ename: 'ValueError', evalue: 'no', traceback: ['\u001b[0;31mValueError\u001b[0m: no'] }] },
    { index: 3, id: 'd', source: 'never()' },
  ] } }, 'failed')
  await expect(panel.locator('pre')).toHaveText(['print("hi")', 'hi\nthere\n', 'plot()', 'boom()', 'ValueError: no', 'never()'])
  const image = panel.getByRole('img', { name: 'Cell output' })
  await expect(image).toHaveJSProperty('naturalWidth', 1)
  await expect(panel.getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0)
})

test('HTML from a cell is never rendered: its text form shows, or its type', async ({ page }) => {
  const html = '<b id="from-agent">x</b><img src="x" onerror="window.pwned = true">'
  const panel = await open(page, 'cell', { json: { edit_mode: 'append', cells: [{ index: 0, id: 'a', source: 'df', outputs: [
    { output_type: 'execute_result', data: { 'text/html': [html], 'text/plain': ['   a\n', '0  1'] } },
    { output_type: 'display_data', data: { 'text/html': html } },
  ] }] } }, 'succeeded')
  await expect(panel.locator('pre')).toHaveText(['df', '   a\n0  1'])
  await expect(panel.getByText('Not shown here: text/html. JupyterLab shows it.')).toBeVisible()
  await expect(page.locator('#from-agent')).toHaveCount(0)
  expect(await page.evaluate("'pwned' in window")).toBe(false)
})

test('the outputs of an ended execution need the notebook server', async ({ page }) => {
  const panel = await open(page, 'cell', { status: 503, json: { error: 'notebook "lab" is not running' } }, 'succeeded')
  await expect(panel.getByText(/The cells cannot be shown/)).toBeVisible()
  await expect(panel.getByText(/notebook "lab" is not running/)).toBeVisible()
})

test('the outputs appear when the run ends', async ({ page }) => {
  let ended = false
  await page.route(`**${api}/exec-1`, route => route.fulfill({ json: execution('cell', ended ? 'succeeded' : 'running') }))
  await page.route(`**${api}/exec-1/cells`, route => route.fulfill({ json: { edit_mode: 'append', cells: [
    { index: 0, id: 'a', source: 'work()', ...(ended && { outputs: [{ output_type: 'stream', name: 'stdout', text: ['done'] }] }) },
  ] } }))
  await page.route(new RegExp(`${api}(\\?.*)?$`), route => route.fulfill({ json: [execution('cell', 'running')], headers: { 'X-Total-Count': '1' } }))
  await page.goto('/ui/projects/e2e/agents')
  await page.getByText('train.ipynb').first().click()
  const panel = page.locator('.side-panel-panel')
  await expect(panel.locator('pre')).toHaveText(['work()'])
  ended = true
  await expect(panel.locator('pre')).toHaveText(['work()', 'done'])
})

test('a request that arrives while the list is open shows without a reload', async ({ page }) => {
  let rows: unknown[] = []
  await page.route(new RegExp(`${api}(\\?.*)?$`), route => route.fulfill({ json: rows, headers: { 'X-Total-Count': String(rows.length) } }))
  await page.goto('/ui/projects/e2e/agents')
  await expect(page.getByText('No agent executions yet.')).toBeVisible()
  rows = [execution('cell')]
  await expect(page.getByText('train.ipynb').first()).toBeVisible({ timeout: 10_000 })
})
