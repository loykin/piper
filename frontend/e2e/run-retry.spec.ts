import { expect, test, type APIRequestContext } from '@playwright/test'

// Retry continues a failed run on its own page: no confirmation, no new run,
// and the page goes live again, its log included.

const api = 'http://127.0.0.1:18080/api/projects/e2e'

async function ok(res: Awaited<ReturnType<APIRequestContext['get']>>) {
  expect(res.ok(), `${res.url()} → ${res.status()} ${await res.text()}`).toBeTruthy()
  return res
}

/** A run whose second step fails while the credential `gate` says "closed". */
async function failedRun(request: APIRequestContext, gate: string, seconds = 1): Promise<string> {
  await ok(await request.post(`${api}/credentials`, { data: { name: gate, kind: 'generic', data: { gate: 'closed' } } }))
  const created = await ok(await request.post(`${api}/runs`, { data: { yaml: `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: ${gate}
spec:
  steps:
    - name: prep
      run:
        command: ["sh", "-c", "echo from-prep > $PIPER_OUTPUT_DIR/data.txt"]
      outputs:
        - name: data
          path: data.txt
    - name: train
      depends_on: [prep]
      run:
        command: ["sh", "-c", "echo attempt starts $(date +%s); sleep ${seconds}; test $GATE = open && cat $PIPER_INPUT_DIR/data/data.txt"]
      inputs:
        - name: data
          from: prep/data
      options:
        env:
          - name: GATE
            valueFrom:
              credentialRef:
                name: ${gate}
                key: gate
` } }))
  const id = ((await created.json()) as { run_id: string }).run_id
  await expect.poll(async () => {
    const detail = await ok(await request.get(`${api}/runs/${id}`))
    return ((await detail.json()) as { run: { status: string } }).run.status
  }, { timeout: 30_000 }).toBe('failed')
  return id
}

test('retry continues the run on its page', async ({ page, request }) => {
  const gate = `retry-${Date.now()}`
  const id = await failedRun(request, gate)
  await page.goto(`/ui/projects/e2e/runs/${id}`)
  await page.getByRole('button', { name: 'train', exact: true }).click()
  const starts = page.getByText(/^attempt starts \d+$/)
  await expect(starts).toHaveCount(1)
  const first = (await starts.textContent())!
  const retry = page.getByRole('button', { name: 'Retry', exact: true })
  await expect(retry).toHaveCount(1)
  await expect(retry).toBeEnabled()

  await ok(await request.post(`${api}/credentials/${gate}/rotate`, { data: { data: { gate: 'open' } } }))
  await retry.click()
  await expect(retry).toBeDisabled()
  // The log is the current attempt's.
  await expect(page.getByText(first, { exact: true })).toHaveCount(0)
  await expect(starts).toHaveCount(1)
  await expect(page.getByText('from-prep', { exact: true })).toBeVisible()
  // The failed attempt's log is still there to choose.
  const attempt = page.getByRole('combobox', { name: 'Attempt' })
  await attempt.click()
  await page.getByRole('option', { name: 'Attempt 1', exact: true }).click()
  await expect(page.getByText(first, { exact: true })).toHaveCount(1)
  await expect(page.getByText('from-prep', { exact: true })).toHaveCount(0)
  await attempt.click()
  await page.getByRole('option', { name: 'Attempt 2 (current)' }).click()
  await expect(page.getByText('from-prep', { exact: true })).toBeVisible()
  await expect(page.getByText('failed', { exact: true })).toHaveCount(0)
  await expect(page.getByText('running', { exact: true })).toHaveCount(0)
  await expect(page).toHaveURL(new RegExp(`/runs/${id}$`))
  await expect(retry).toBeDisabled()

  const detail = (await (await ok(await request.get(`${api}/runs/${id}`))).json()) as { run: { status: string }; steps: { step_name: string; attempts: number }[] }
  expect(detail.run.status).toBe('success')
  expect(Object.fromEntries(detail.steps.map(s => [s.step_name, s.attempts]))).toEqual({ prep: 1, train: 2 })
})

test('a retry sent from elsewhere reaches the log of an open page', async ({ page, request }) => {
  // Longer than the page's 5s run poll: that is how it learns of the retry.
  const id = await failedRun(request, `retry-elsewhere-${Date.now()}`, 7)
  await page.goto(`/ui/projects/e2e/runs/${id}`)
  await page.getByRole('button', { name: 'train', exact: true }).click()
  const starts = page.getByText(/^attempt starts \d+$/)
  await expect(starts).toHaveCount(1)
  const first = (await starts.textContent())!
  const search = page.getByPlaceholder('Search logs')
  await search.fill('attempt')

  await ok(await request.post(`${api}/runs/${id}/retry`))
  await expect(page.getByText(first, { exact: true })).toHaveCount(0, { timeout: 20_000 })
  await expect(starts).toHaveCount(1)
  await expect(search).toHaveValue('attempt')
})

test('a run is named, renamed and rerun under the same name', async ({ page, request }) => {
  const name = `named-${Date.now()}`
  const template = (await (await ok(await request.post(`${api}/pipeline-templates`, { data: { yaml: `apiVersion: piper/v1
kind: Pipeline
metadata: {name: ${name}}
spec:
  steps:
    - name: hello
      run: {command: [echo, hello]}
` } }))).json()) as { id: string }
  const { run_id: id } = (await (await ok(await request.post(`${api}/pipeline-templates/${template.id}/run`, { data: { name: ' first try ' } }))).json()) as { run_id: string }
  await page.goto('/ui/projects/e2e/runs')
  const row = page.getByRole('row').filter({ hasText: id })
  await expect(row).toContainText('first try')
  // An action that is not available still says what it is, and does nothing.
  const retry = row.getByRole('button', { name: 'Retry', exact: true })
  await expect(retry).toBeDisabled()
  await retry.hover()
  await expect(page.getByText('Retry: only for a failed run')).toBeVisible()
  await retry.click({ force: true })
  await expect(page.locator('.side-panel-panel')).toHaveCount(0)

  await page.goto(`/ui/projects/e2e/runs/${id}`)
  await page.getByRole('button', { name: 'Rename Run' }).click()
  await expect(page.locator('#run-name')).toHaveValue('first try')
  await page.locator('#run-name').fill('second try')
  await page.locator('#run-name').press('Enter')
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page.getByText('second try')).toBeVisible()
  const rerun = page.getByRole('button', { name: 'Rerun', exact: true })
  await expect(rerun).toBeEnabled({ timeout: 20_000 })
  await rerun.click()
  await expect(page).not.toHaveURL(new RegExp(`/runs/${id}$`))
  await expect(page.getByText('second try')).toBeVisible()
})

test('retry from the list and the panel, and a refused retry says why', async ({ page, request }) => {
  const gate = `retry-list-${Date.now()}`
  const id = await failedRun(request, gate)
  await page.goto('/ui/projects/e2e/runs')
  const row = page.getByRole('row').filter({ hasText: gate })
  const inRow = row.getByRole('button', { name: 'Retry', exact: true })
  await inRow.click()
  await expect(inRow).toBeDisabled()
  await expect(inRow).toBeEnabled({ timeout: 30_000 }) // the gate is still closed

  await row.getByText(gate).first().click()
  const panel = page.locator('.side-panel-panel')
  await page.route(`**/runs/${id}/retry`, route => route.fulfill({ status: 409, json: { error: 'the run is running: only a failed run can be retried' } }))
  await panel.getByRole('button', { name: 'Retry', exact: true }).click()
  await expect(panel.getByText('the run is running: only a failed run can be retried')).toBeVisible()
})
