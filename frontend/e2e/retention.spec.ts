import { expect, test } from '@playwright/test'

const api = 'http://127.0.0.1:18080/api/projects/e2e'
const page = '/ui/projects/e2e/retention'

test.afterEach(async ({ request }) => {
  expect((await request.put(`${api}/retention`, { data: { files_days: null, run_days: null } })).ok()).toBeTruthy()
})

test('periods are saved after what they delete is confirmed', async ({ page: tab, request }) => {
  // No run of the test server is old, so what is due is played.
  await tab.route(url => url.pathname.endsWith('/retention/preview'), route => {
    const days = new URL(route.request().url()).searchParams.get('files_days')
    return route.fulfill({ json: days === '30'
      ? { files: 41, runs: 0, oldest: '2026-01-02T12:00:00Z', kept: { keep: 2, in_use: 1, newest: 0 } }
      : { files: 0, runs: 0, kept: { keep: 0, in_use: 0, newest: 0 } } })
  })
  await tab.goto(page)
  const save = tab.getByRole('button', { name: 'Save Retention' })
  await expect(tab.getByRole('status').filter({ hasText: 'deletes nothing' })).toBeVisible()
  await expect(save).toBeDisabled()

  await tab.getByLabel('Delete Runs', { exact: true }).click()
  await tab.getByRole('option', { name: 'After a number of days' }).click()
  await tab.getByLabel('Delete Runs Days').fill('60')
  await tab.getByLabel('Delete Files', { exact: true }).click()
  await tab.getByRole('option', { name: 'After a number of days' }).click()
  await expect(tab.getByText('Files cannot be kept longer than their run (60 days).')).toBeVisible()
  await expect(save).toBeDisabled()
  await tab.getByLabel('Delete Files Days').fill('30')
  await expect(tab.getByRole('status').filter({ hasText: 'the files of 41 runs' })).toContainText('3 due runs are kept: 2 marked Keep, 1 in use.')

  await tab.getByRole('button', { name: 'Cancel' }).click()
  await expect(tab.getByLabel('Delete Files Days')).toHaveCount(0)
  await tab.getByLabel('Delete Files', { exact: true }).click()
  await tab.getByRole('option', { name: 'After a number of days' }).click()
  await tab.getByLabel('Delete Files Days').fill('30')
  await tab.getByLabel('Delete Runs', { exact: true }).click()
  await tab.getByRole('option', { name: 'After a number of days' }).click()
  await tab.getByLabel('Delete Runs Days').fill('60')
  await expect(tab.getByRole('status').filter({ hasText: 'the files of 41 runs' })).toBeVisible()
  await save.click()
  const dialog = tab.getByRole('alertdialog')
  await expect(dialog).toContainText('the files of 41 runs')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  expect(await (await request.get(`${api}/retention`)).json()).toMatchObject({ files_days: null, run_days: null })
  await save.click()
  await dialog.getByRole('button', { name: 'Apply Retention' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(save).toBeDisabled()
  expect(await (await request.get(`${api}/retention`)).json()).toMatchObject({ files_days: 30, run_days: 60 })
  await tab.reload()
  await expect(tab.getByLabel('Delete Files Days')).toHaveValue('30')
})

test('a Member without the page says so', async ({ page: tab }) => {
  await tab.route(url => url.pathname === '/api/projects/e2e/retention', route => route.fulfill({ status: 404, json: { error: 'not found' } }))
  await tab.goto(page)
  await expect(tab.getByText(/runs an older version of Piper/)).toBeVisible()
})

test('a run is kept from its page, and tells when it is deleted', async ({ page: tab, request }) => {
  expect((await request.put(`${api}/retention`, { data: { files_days: 30, run_days: 60 } })).ok()).toBeTruthy()
  const created = await request.post(`${api}/runs`, { data: { yaml: `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: kept-${Date.now()}
spec:
  steps:
    - name: fail
      run:
        command: ["sh", "-c", "exit 1"]
` } })
  const id = ((await created.json()) as { run_id: string }).run_id
  await expect.poll(async () => ((await (await request.get(`${api}/runs/${id}`)).json()) as { run: { status: string } }).run.status, { timeout: 30_000 }).toBe('failed')
  await tab.goto(`/ui/projects/e2e/runs/${id}`)
  await expect(tab.getByText(/Files are deleted on .+ The run is deleted on /)).toBeVisible()
  await tab.getByRole('button', { name: 'Keep', exact: true }).click()
  await expect(tab.getByText('Marked Keep. Never deleted.')).toBeVisible()
  expect(await (await request.get(`${api}/runs/${id}`)).json()).toMatchObject({ run: { keep: true }, retention: { held_by: 'keep' } })
  await tab.getByRole('button', { name: 'Stop Keeping' }).click()
  await expect(tab.getByRole('button', { name: 'Keep', exact: true })).toBeVisible()

  // Its files gone, the page says so instead of showing nothing.
  await tab.route(url => url.pathname === `/api/projects/e2e/runs/${id}`, async route => {
    const detail = await (await route.fetch()).json() as { run: object }
    await route.fulfill({ json: { ...detail, run: { ...detail.run, deletion: 'files_done', files_deleted_at: '2026-03-03T12:00:00Z' } } })
  })
  await tab.reload()
  await expect(tab.getByText(/Files and logs were deleted on .+ by the project's retention\./)).toBeVisible()
})
