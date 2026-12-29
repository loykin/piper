import { expect, test } from '@playwright/test'

const backend = 'http://127.0.0.1:18080'
const projectID = 'e2e'
const projectBase = `/api/projects/${projectID}`
const uiBase = `/ui/projects/${projectID}`

test('creates a sweep through the rendered form and lists its server aggregate', async ({ page }) => {
  const suffix = Date.now()
  const pipelineName = `sweep-pipeline-${suffix}`
  const experimentName = `sweep-${suffix}`
  const yaml = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: ${pipelineName}
spec:
  steps:
    - name: trial
      params: {rate: 0.05}
      run:
        command: [sh, -c, "echo trial"]
`
  const created = await page.request.post(`${backend}${projectBase}/pipeline-templates`, { data: { yaml } })
  expect(created.ok()).toBeTruthy()

  await page.goto(`${uiBase}/experiments`)
  await page.getByRole('button', { name: 'New Sweep' }).click()
  await expect(page).toHaveURL(new RegExp(`${uiBase}/experiments/new$`))
  await page.locator('#experiment-name').fill(experimentName)
  await page.locator('#sweep-pipeline').click()
  await page.getByRole('option', { name: `${pipelineName} v1`, exact: true }).click()

  // The table starts with the template's own values, and a new run with those of the last.
  await expect(page.getByLabel('rate of run 1')).toHaveValue('0.05')
  await page.getByLabel('rate of run 1').fill('0.1')
  await page.getByRole('button', { name: 'Add Run' }).click()
  await page.getByLabel('rate of run 2').fill('0.2')
  await page.getByRole('tab', { name: 'JSON' }).click()
  await expect(page.locator('#sweep-trials')).toHaveValue('[\n  {"rate": 0.1},\n  {"rate": 0.2}\n]')

  // The JSON is the same trials: broken it closes the table, and a name of its own is a column there.
  await page.locator('#sweep-trials').fill('[{')
  await expect(page.getByText('Enter valid JSON.')).toBeVisible()
  await expect(page.getByRole('tab', { name: 'Table' })).toBeDisabled()
  await page.locator('#sweep-trials').fill('[{"rate":0.1},{"rate":0.2,"sizes":[8,4],"opts":{"seed":7}}]')
  await expect(page.getByText('Not a parameter of this pipeline: sizes, opts.')).toBeVisible()
  await page.getByRole('tab', { name: 'Table' }).click()
  await expect(page.getByLabel('sizes of run 2')).toHaveValue('[8,4]')
  await page.getByRole('button', { name: 'Create Sweep' }).click()

  await expect(page).toHaveURL(new RegExp(`${uiBase}/experiments$`))
  await expect(page.getByText(experimentName, { exact: true })).toBeVisible()
  const response = await page.request.get(`${backend}${projectBase}/experiments?name=${experimentName}&limit=1&offset=0`)
  expect(response.ok()).toBeTruthy()
  expect(response.headers()['x-total-count']).toBe('1')
  const rows = await response.json() as Array<{ name: string; runs: number; success: number; failed: number; running: number; latest: string }>
  expect(rows).toHaveLength(1)
  expect(rows[0].name).toBe(experimentName)
  expect(rows[0].runs).toBe(2)
  expect(rows[0].success + rows[0].failed + rows[0].running).toBeLessThanOrEqual(2)
  expect(rows[0].latest).not.toBe('')

  await page.getByText(experimentName, { exact: true }).click()
  const compared = page.locator('.side-panel-panel')
  await expect(compared.getByText('[8,4]', { exact: true })).toBeVisible()
  await expect(compared.getByText('{"seed":7}', { exact: true })).toBeVisible()
})

test('the only pipeline is chosen like any other, not preselected', async ({ page }) => {
  await page.route(`**${projectBase}/pipeline-templates*`, route => route.fulfill({
    json: [{ id: 'only', name: 'only', version: 1, yaml: 'spec: {steps: []}', created_at: '2026-10-21T00:00:00Z' }], headers: { 'X-Total-Count': '1' },
  }))
  await page.goto(`${uiBase}/experiments/new`)
  const pipeline = page.locator('#sweep-pipeline')
  await expect(pipeline).toBeEnabled()
  await expect(pipeline).toContainText('Select a pipeline')
  await pipeline.click()
  await page.getByRole('option', { name: 'only v1', exact: true }).click()
  await expect(pipeline).toContainText('only v1')
  await expect(page.getByText('This pipeline has no parameters to vary.')).toBeVisible()
})
