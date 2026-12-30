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

test('comparison shows precise metrics before parameter columns', async ({ page }) => {
  const name = 'precision-check'
  const started = '2026-10-21T00:00:00Z'
  await page.route(`**${projectBase}/experiments?*`, route => route.fulfill({
    json: [{ name, runs: 2, success: 2, failed: 0, running: 0, latest: started }], headers: { 'X-Total-Count': '1' },
  }))
  await page.route(`**${projectBase}/runs?experiment=${name}*`, route => {
    const ids = ['precision', 'reference']
    return route.fulfill({ json: ids.map(id => ({
      id, status: 'success', started_at: started,
      step_inputs: { fit: { defaults: { epochs: 17, seed: 41 }, effective: { epochs: 17, seed: id === 'precision' ? 42 : 41 } } },
    })) })
  })
  await page.route(`**${projectBase}/runs/reference/metrics/latest`, route => route.fulfill({
    json: [{ step_name: 'fit', key: 'count', value: 15260 }],
  }))
  await page.route(`**${projectBase}/runs/precision/metrics/latest`, route => route.fulfill({
    json: [{ step_name: 'fit', key: 'loss', value: 0.0000123 }, { step_name: 'fit', key: 'count', value: 15262 }],
  }))
  await page.goto(`${uiBase}/experiments`)
  await page.getByText(name, { exact: true }).click()
  const panel = page.locator('.side-panel-panel')
  await expect(panel.getByText('15262', { exact: true })).toBeVisible()
  const loss = panel.getByText('0.0000123', { exact: true })
  await expect(loss).toBeVisible()
  const seed = panel.getByText('42', { exact: true })
  expect(await loss.evaluate(el => el.getBoundingClientRect().right)).toBeLessThanOrEqual(
    await seed.evaluate(el => el.getBoundingClientRect().left))
  await expect(seed).toBeInViewport({ ratio: 1 })
  expect(await seed.evaluate(el => el.getBoundingClientRect().left)).toBeLessThan(
    await panel.getByText('17', { exact: true }).first().evaluate(el => el.getBoundingClientRect().left))
  const baseline = panel.getByRole('button', { name: 'Baseline reference' })
  await baseline.click()
  await expect(panel.getByText('Δ +2', { exact: true })).toBeVisible()
  await expect(panel.getByText(/^Δ/)).toHaveCount(1)
  const count = panel.getByRole('button', { name: /fit\/count/ })
  await count.click()
  await expect(count).toContainText('desc')
  await count.click()
  await expect(count).toContainText('asc')
  await expect(panel.getByRole('button', { name: /^Baseline / }).first()).toHaveAccessibleName('Baseline reference')
  await expect(baseline).toHaveAttribute('aria-pressed', 'true')
  await expect(panel.getByText('Δ +2', { exact: true })).toBeVisible()
  await baseline.click()
  await expect(panel.getByText(/^Δ/)).toHaveCount(0)
})

test('ranks final scores across history pages and shows the same values in run detail', async ({ page }) => {
  const name = `rank-${Date.now()}`
  const yaml = `apiVersion: piper/v1
kind: Pipeline
metadata: {name: ${name}}
spec:
  steps:
    - name: fit
      params: {first: 99, last: 10}
      run:
        command:
          - sh
          - -c
          - |
            echo PIPER_METRIC score=$PIPER_PARAM_first
            echo PIPER_METRIC score=$PIPER_PARAM_last
            if [ "$PIPER_PARAM_first" = 99 ]; then
              i=0
              while [ $i -lt 1000 ]; do echo PIPER_METRIC epoch=$i; i=$((i+1)); done
            fi
`
  const created = await page.request.post(`${backend}${projectBase}/pipeline-templates`, { data: { yaml } })
  expect(created.ok()).toBeTruthy()
  await page.goto(`${uiBase}/experiments/new`)
  await page.locator('#experiment-name').fill(name)
  await page.locator('#sweep-pipeline').click()
  await page.getByRole('option', { name: `${name} v1`, exact: true }).click()
  await page.getByRole('button', { name: 'Add Run' }).click()
  await page.getByLabel('first of run 2').fill('80')
  await page.getByLabel('last of run 2').fill('75')
  const submitted = page.waitForResponse(response => response.url().endsWith('/sweep') && response.status() === 201)
  await page.getByRole('button', { name: 'Create Sweep' }).click()
  const { run_ids: [a, b] } = await (await submitted).json() as { run_ids: string[] }
  await page.getByText(name, { exact: true }).click()
  const panel = page.locator('.side-panel-panel')
  await expect(panel.getByText('999', { exact: true })).toBeVisible({ timeout: 25000 })
  const score = panel.getByRole('button', { name: /fit\/score/ })
  await score.click()
  const first = panel.getByRole('button', { name: /^Baseline / }).first()
  await expect(first).toHaveAccessibleName(`Baseline ${b}`)
  await panel.getByRole('button', { name: `Baseline ${a}` }).click()
  await expect(panel.getByText('Δ +65', { exact: true })).toBeVisible()
  await score.click()
  await expect(first).toHaveAccessibleName(`Baseline ${a}`)

  const api = `${backend}${projectBase}/runs`
  const sorted = await page.request.get(`${api}?experiment=${name}&metric_step=fit&metric_key=score&metric_order=desc&limit=1`)
  expect(sorted.headers()['x-total-count']).toBe('2')
  expect((await sorted.json())[0].id).toBe(b)
  const history = await page.request.get(`${api}/${a}/metrics`)
  const points = await history.json()
  expect(points).toHaveLength(1000)
  expect(points.at(-1).value).toBe(997)
  const cursor = history.headers()['x-next-cursor']
  const tail = await page.request.get(`${api}/${a}/metrics`, { params: { cursor } })
  expect((await tail.json()).at(-1).value).toBe(999)
  await page.goto(`${uiBase}/runs/${a}`)
  for (const [key, value] of [['score', '10'], ['epoch', '999']]) {
    const label = page.getByText(`fit/${key}`, { exact: true })
    await expect(label.locator('..')).toContainText(value)
  }
})
