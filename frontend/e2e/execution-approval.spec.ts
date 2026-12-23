import { expect, test, type Page } from '@playwright/test'

// Approving an agent's execution shows the code it would run. The rows are
// mocked: no Jupyter server runs here, and the server side (what is read,
// what is refused) is tested in internal/notebook/execution.

const api = '/api/projects/e2e/notebook-executions'

function execution(kind: 'cell' | 'notebook', status = 'awaiting_approval') {
  return {
    id: 'exec-1', project_id: 'e2e', notebook_name: 'lab', notebook_path: 'train.ipynb', kind,
    status, current_cell: 0, total_cells: 1,
    queued_at: '2026-12-05T00:00:00Z', updated_at: '2026-12-05T00:00:00Z',
  }
}

async function open(page: Page, kind: 'cell' | 'notebook', code: { status?: number; json: unknown }, status?: string) {
  const row = execution(kind, status)
  await page.route(new RegExp(`${api}(\\?.*)?$`), route => route.fulfill({ json: [row], headers: { 'X-Total-Count': '1' } }))
  await page.route(`**${api}/exec-1`, route => route.fulfill({ json: row }))
  await page.route(`**${api}/exec-1/code`, route => route.fulfill(code))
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
  const panel = await open(page, 'cell', { status: 409, json: { error: 'notebook "lab" is not running' } })
  await expect(panel.getByText(/The code cannot be shown/)).toBeVisible()
  await expect(panel.getByText(/notebook "lab" is not running/)).toBeVisible()
  await expect(panel.getByRole('button', { name: 'Approve', exact: true })).toBeDisabled()
  await expect(panel.getByRole('button', { name: 'Deny', exact: true })).toBeEnabled()
})

test('an execution that is not awaiting approval has no code section', async ({ page }) => {
  const panel = await open(page, 'cell', { status: 409, json: { error: 'no longer waiting for approval' } }, 'succeeded')
  await expect(panel.getByText('Target', { exact: true })).toBeVisible()
  await expect(panel.getByText('Code', { exact: true })).toHaveCount(0)
})
