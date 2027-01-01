import { readFile } from 'node:fs/promises'
import { expect, test } from '@playwright/test'
import { answerList, mockLatestMetrics, mockTemplates } from './mock'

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
      params: {rate: 0.05, epochs: 17}
      run:
        command: [sh, -c, 'sleep 1 && echo PIPER_METRIC seen_rate=$PIPER_PARAM_rate && echo PIPER_METRIC seen_epochs=$PIPER_PARAM_epochs']
`
  const created = await page.request.post(`${backend}${projectBase}/pipeline-templates`, { data: { yaml } })
  expect(created.ok()).toBeTruthy()

  await page.goto(`${uiBase}/experiments`)
  await page.getByRole('button', { name: 'New Sweep' }).click()
  await expect(page).toHaveURL(new RegExp(`${uiBase}/experiments/new$`))
  await page.locator('#experiment-name').fill(experimentName)
  await page.locator('#sweep-pipeline').click()
  await page.getByRole('option', { name: `${pipelineName} v1`, exact: true }).click()

  // Template values are separate from run overrides.
  await expect(page.getByText('0.05', { exact: true })).toBeVisible()
  await expect(page.getByLabel('rate of run 1')).toHaveValue('')
  await page.getByLabel('rate of run 1').fill('0.1')
  await page.getByRole('button', { name: 'Add Run' }).click()
  await expect(page.getByLabel('rate of run 2')).toHaveValue('')
  await page.getByLabel('rate of run 2').fill('0.2')
  await page.getByRole('tab', { name: 'JSON' }).click()
  await expect(page.locator('#sweep-trials')).toHaveValue('[\n  {"params": {"rate": 0.1}},\n  {"params": {"rate": 0.2}}\n]')

  // The JSON is the same trials: broken it closes the table, and a name of its own is a row there.
  await page.locator('#sweep-trials').fill('[{')
  await expect(page.getByText('Enter valid JSON.')).toBeVisible()
  await expect(page.getByRole('tab', { name: 'Table' })).toBeDisabled()
  await page.locator('#sweep-trials').fill('[{"params":{"rate":0.1}},{"params":{"rate":0.2,"sizes":[8,4],"opts":{"seed":7}}}]')
  await expect(page.getByText('Not a parameter of this pipeline: sizes, opts.')).toBeVisible()
  await page.getByRole('tab', { name: 'Table' }).click()
  await expect(page.getByLabel('sizes of run 2')).toHaveValue('[8,4]')
  // An empty text is an override, unlike an empty field, and a text keeps its quotes beside numbers.
  await page.getByRole('tab', { name: 'JSON' }).click()
  await page.locator('#sweep-trials').fill('[{"params":{"rate":0.1}},{"params":{"rate":"0.2","sizes":[8,4],"opts":{"seed":7},"note":""}}]')
  await page.getByRole('tab', { name: 'Table' }).click()
  await expect(page.getByLabel('rate of run 2')).toHaveValue('"0.2"')
  await expect(page.getByLabel('note of run 2')).toHaveValue('""')
  await page.getByLabel('note of run 2').fill('')
  await expect(page.getByLabel('note of run 2')).toHaveCount(0)
  await page.getByLabel('rate of run 2').fill('0.2')
  await page.getByLabel('Name of run 2').fill('fast rate')
  await expect(page.getByText('This sweep starts 2 runs.')).toBeVisible()
  await page.getByRole('button', { name: 'Create Sweep' }).click()

  await expect(page).toHaveURL(new RegExp(`${uiBase}/experiments$`))
  await expect(page.getByText(experimentName, { exact: true })).toBeVisible()
  const response = await page.request.get(`${backend}${projectBase}/experiments?search=${experimentName}&limit=1&offset=0`)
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
  await expect(compared.getByRole('button', { name: /^Baseline / }).filter({ hasText: 'fast rate' })).toHaveCount(1)
  await expect(compared.getByTitle('17', { exact: true })).toHaveCount(2)
  await expect(compared.getByTitle('0.2 (default: 0.05)')).toBeVisible()
  await compared.getByRole('button', { name: 'Differences Only' }).click()
  await expect(compared.getByTitle('17', { exact: true })).toHaveCount(0)
  // The command reports what it actually received while the panel stays open.
  await expect(compared.getByText('seen_epochs', { exact: true })).toBeVisible({ timeout: 20000 })
  await expect(compared.getByText('17', { exact: true })).toHaveCount(2)
  await expect(compared.getByText('0.1', { exact: true })).toHaveCount(2)
  await expect(compared.getByText('0.2', { exact: true })).toHaveCount(2)
  await expect(compared.getByText('[8,4]', { exact: true })).toBeVisible()
  await expect(compared.getByText('{"seed":7}', { exact: true })).toBeVisible()
})

test('the only pipeline is chosen like any other, not preselected', async ({ page }) => {
  await mockTemplates(page, projectBase, [{ id: 'only', name: 'only', version: 1, yaml: 'spec: {steps: []}', created_at: '2026-10-21T00:00:00Z' }])
  await page.goto(`${uiBase}/experiments/new`)
  const pipeline = page.locator('#sweep-pipeline')
  await expect(pipeline).toBeEnabled()
  await expect(pipeline).toContainText('Select a pipeline')
  await pipeline.click()
  await page.getByRole('option', { name: 'only v1', exact: true }).click()
  await expect(pipeline).toContainText('only v1')
  await expect(page.getByText('This pipeline has no parameters to vary.')).toBeVisible()
})

test('25 parameters fit three runs and only overrides are submitted', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 })
  const params = Object.fromEntries(Array.from({ length: 25 }, (_, i) => [`parameter_${i}`, i]))
  await mockTemplates(page, projectBase, [{ id: 'many', name: 'many', version: 1, yaml: JSON.stringify({ spec: { steps: [{ params }] } }) }])
  await page.goto(`${uiBase}/experiments/new`)
  await page.locator('#sweep-pipeline').click()
  await page.getByRole('option', { name: 'many v1' }).click()
  const add = page.getByRole('button', { name: 'Add Run' })
  await add.click()
  await add.click()
  const last = page.getByLabel('parameter_24 of run 3')
  await expect(last).toBeVisible()
  expect(await last.evaluate(input => {
    for (let el = input.parentElement; el; el = el.parentElement) {
      if (el.scrollWidth > el.clientWidth + 1) return false
    }
    return true
  })).toBe(true)
  await last.fill('0')
  await page.getByLabel('parameter_0 of run 2').fill('12')
  await page.getByRole('button', { name: 'Overrides Only' }).click()
  await expect(page.getByLabel('parameter_1 of run 2')).toHaveCount(0)
  await expect(last).toBeVisible()
  await page.getByPlaceholder('Search parameters…').fill('PARAMETER_0')
  await expect(last).toHaveCount(0)
  await expect(page.getByLabel('parameter_0 of run 2')).toHaveValue('12')
  await page.getByRole('tab', { name: 'JSON' }).click()
  expect(JSON.parse(await page.locator('#sweep-trials').inputValue())).toEqual([
    { params: {} }, { params: { parameter_0: 12 } }, { params: { parameter_24: 0 } }])
})

test('value lists fill the table with every combination, up to the limit', async ({ page }) => {
  let sent: unknown
  await mockTemplates(page, projectBase, [{ id: 'grid', name: 'grid', version: 1, yaml: JSON.stringify({ spec: { steps: [{ params: { lr: 0.01, optimizer: 'adam', epochs: 5 } }] } }) }])
  await page.route(`**${projectBase}/pipeline-templates/grid/sweep`, route => {
    sent = route.request().postDataJSON()
    return route.fulfill({ status: 201, json: { experiment: 'grid', run_ids: [] } })
  })
  await page.goto(`${uiBase}/experiments/new`)
  await page.locator('#experiment-name').fill('grid')
  await page.locator('#sweep-pipeline').click()
  await page.getByRole('option', { name: 'grid v1' }).click()
  await page.getByLabel('epochs of run 1').fill('9')
  await page.getByRole('tab', { name: 'Value Lists' }).click()
  const fill = page.getByRole('button', { name: 'Fill Table' })
  await expect(fill).toBeDisabled()
  await page.getByLabel('Values of lr').fill(Array.from({ length: 51 }, (_, i) => i).join(','))
  await page.getByLabel('Values of optimizer').fill('adam, sgd')
  await expect(page.getByText('51 × 2 = 102 runs. A sweep starts at most 100.')).toBeVisible()
  await expect(fill).toBeDisabled()
  await page.getByLabel('Values of lr').fill('0.1, 0.01')
  await expect(page.getByText('2 × 2 = 4 runs. They replace the 1 run in the table.')).toBeVisible()
  // Create does not leave the lists out in silence.
  await page.getByRole('button', { name: 'Create Sweep' }).click()
  await expect(page.getByText('press Fill Table in Value Lists')).toBeVisible()
  await fill.click()
  await expect(page.getByText('This sweep starts 4 runs.')).toBeVisible()
  await expect(page.getByLabel('optimizer of run 4')).toHaveValue('sgd')
  // One combination less, and one with a name.
  await page.getByRole('button', { name: 'Remove Run 1' }).click()
  await page.getByLabel('Name of run 1').fill('slow')
  await page.getByRole('button', { name: 'Create Sweep' }).click()
  await expect(page).toHaveURL(new RegExp(`${uiBase}/experiments$`))
  expect(sent).toEqual({ experiment: 'grid', runs: [
    { name: 'slow', params: { lr: 0.1, optimizer: 'sgd' } },
    { params: { lr: 0.01, optimizer: 'adam' } },
    { params: { lr: 0.01, optimizer: 'sgd' } },
  ] })
})

test('long parameter and metric names stay inside their column', async ({ page }) => {
  const key = 'long_parameter_without_spaces_01234567890123456789'
  const run = { id: 'long-label', project_id: projectID, status: 'success', pipeline_name: 'compare',
    started_at: '2026-10-21T00:00:00Z', pipeline_yaml: 'spec: {steps: []}', params_json: JSON.stringify({ [key]: 'x'.repeat(80) }) }
  const url = `**${projectBase}/runs/${run.id}`
  await page.route(url, route => route.fulfill({ json: { run, steps: [], retention: {} } }))
  await page.route(`${url}/steps`, route => route.fulfill({ json: [] }))
  await page.route(`${url}/metrics/latest`, route => route.fulfill({ json: [{ step_name: 'compare', key, value: 0.0000123 }] }))
  await page.goto(`${uiBase}/runs/${run.id}`)
  for (const width of [1280, 480]) {
    await page.setViewportSize({ width, height: 800 })
    // The parameter and the metric have the same name.
    for (const label of [page.locator('dt', { hasText: key }).first(), page.locator('dt', { hasText: key }).last()]) {
      await expect(label).toBeVisible()
      expect(await label.evaluate(el => {
        const value = el.nextElementSibling!
        return el.scrollWidth <= el.clientWidth + 1 && value.scrollWidth <= value.clientWidth + 1 &&
          el.getBoundingClientRect().right <= value.getBoundingClientRect().left
      })).toBe(true)
    }
  }
})

test('comparison shows precise metrics before parameter columns', async ({ page }) => {
  const name = 'precision-check'
  const started = '2026-10-21T00:00:00Z'
  await page.route(`**${projectBase}/experiments?*`, route => route.fulfill({
    json: [{ name, runs: 2, success: 2, failed: 0, running: 0, latest: started }], headers: { 'X-Total-Count': '1' },
  }))
  await page.route(`**${projectBase}/runs?experiment=${name}*`, route => {
    const ids = ['precision', 'reference']
    return answerList(route, ids.map(id => ({
      id, status: 'success', started_at: started,
      step_inputs: { fit: { defaults: { epochs: 17, seed: 41 }, effective: { epochs: 17, seed: id === 'precision' ? 42 : 41 } } },
    })))
  })
  await mockLatestMetrics(page, projectBase, () => ['precision', 'reference'], i => i === 0
    ? [{ step_name: 'fit', key: 'loss', value: 0.0000123 }, { step_name: 'fit', key: 'count', value: 15262 }]
    : [{ step_name: 'fit', key: 'count', value: 15260 }])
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
  const count = panel.getByRole('button', { name: /count/ })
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
  const score = panel.getByRole('button', { name: /score/ })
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
    await expect(page.getByTitle(`fit/${key}`).locator('xpath=../..')).toContainText(value)
  }
})

test('charts show each run once, never a missing metric as zero, and open the run', async ({ page }) => {
  const name = 'charts / 100%'
  const started = '2026-10-21T00:00:00Z'
  // Scores are -3 to 3: run 3 ends at a real 0 and run 2 has none.
  const ids = Array.from({ length: 7 }, (_, i) => `chart-run-${i}`)
  await page.route(`**${projectBase}/experiments?*`, route => route.fulfill({
    json: [{ name, runs: 7, success: 7, failed: 0, running: 0, latest: started }], headers: { 'X-Total-Count': '1' },
  }))
  await page.route(url => url.pathname === `${projectBase}/runs` && url.searchParams.get('experiment') === name, route => answerList(route, ids.map((id, i) => ({
      id, status: 'success', started_at: started, pipeline_name: 'fit', ...(i === 0 ? { name: 'small rate' } : {}),
      step_inputs: { fit: { defaults: { rate: 1, epochs: 5 }, effective: { rate: i + 1, epochs: 5 } } },
    }))))
  await mockLatestMetrics(page, projectBase, () => ids, i => [
    { step_name: 'fit', key: 'loss', value: 10 - i }, ...(i === 2 ? [] : [{ step_name: 'fit', key: 'score', value: i - 3 }])])
  // Score was recorded three times, loss once.
  await page.route(`**${projectBase}/runs/chart-run-*/metrics?*`, route => {
    const i = Number(new URL(route.request().url()).pathname.match(/chart-run-(\d)/)![1])
    return route.fulfill({ json: [{ step_name: 'fit', key: 'loss', value: 10 - i, ts: started }, ...(i === 2 ? [] : [i - 5, i - 4, i - 3].map(value => ({ step_name: 'fit', key: 'score', value, ts: started })))] })
  })
  await page.route(`**${projectBase}/runs/chart-run-6`, route => route.fulfill({
    json: { run: { id: 'chart-run-6', status: 'success', pipeline_name: 'fit', started_at: started }, steps: [], retention: {} },
  }))
  await page.goto(`${uiBase}/experiments`)
  await page.getByText(name, { exact: true }).click()
  await page.locator('.side-panel-panel').getByRole('button', { name: 'Baseline chart-run-3' }).click()
  await page.getByRole('button', { name: 'Open Charts' }).click()

  // The baseline chosen in the panel comes along.
  await expect(page.getByRole('heading', { name })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Baseline chart-run-3' })).toHaveAttribute('aria-pressed', 'true')
  const score = page.getByRole('region', { name: 'score', exact: true })
  const loss = page.getByRole('region', { name: 'loss', exact: true })
  await expect(score).toContainText('Best: rt-run-6 with 3. Bars show the difference from the baseline rt-run-3. 1 without a value.')
  // The end that is good is guessed from the name, and can be changed.
  await expect(loss).toContainText('Best: rt-run-6 with 4.')
  await loss.getByRole('button', { name: 'Lowest Is Best' }).click()
  await expect(loss).toContainText('Best: small rate with 10.')
  await expect(page.getByRole('region', { name: 'score curve' }).locator('canvas')).toBeVisible()
  await expect(page.getByRole('region', { name: 'loss curve' })).toHaveCount(0)
  const line = page.getByRole('region', { name: 'score curve' }).getByRole('button', { name: 'Show rt-run-6' })
  await line.click()
  await expect(line).toHaveAttribute('aria-pressed', 'false')
  await page.locator('#effect-metric').click()
  await page.getByRole('option', { name: 'score' }).click()
  await page.reload()
  await expect(loss.getByRole('button', { name: 'Highest Is Best' })).toBeVisible()
  await expect(page.locator('#effect-metric')).toContainText('score')

  const at = async (chart: string, x: number, y: number) => {
    const plot = page.getByRole('img', { name: chart }).locator('.u-over')
    await plot.scrollIntoViewIfNeeded()
    const box = (await plot.boundingBox())!
    return [box.x + box.width * x, box.y + box.height * y] as const
  }
  // Choosing a field draws a chart anew; the page stays where it is, also in a window that fits it without that chart.
  await page.setViewportSize({ width: 1440, height: 1100 })
  const axis = page.locator('#effect-metric')
  await page.getByRole('img', { name: 'score by fit/rate' }).evaluate(el => el.scrollIntoView({ block: 'end' }))
  const top = async () => Math.round((await axis.boundingBox())!.y)
  const before = await top()
  await axis.click()
  await page.getByRole('option', { name: 'loss' }).click()
  await expect(page.getByRole('img', { name: 'loss by fit/rate' }).locator('canvas')).toBeVisible()
  expect(await top()).toBe(before)
  await axis.click()
  await page.getByRole('option', { name: 'score' }).click()
  await expect(page.getByRole('img', { name: 'score by fit/rate' }).locator('canvas')).toBeVisible()
  await page.setViewportSize({ width: 1280, height: 720 })

  const tooltip = page.locator('[popover]')
  // Six runs with a score, the best on top, and the baseline in the middle of -3 to 3.
  await page.mouse.move(...await at('score by run', 0.45, 5.5 / 6))
  await expect(tooltip).toContainText('small rate')
  await expect(tooltip).toContainText('Δ-3')
  await expect(tooltip).toContainText('fit/rate1')
  await expect(tooltip).not.toContainText('fit/epochs')

  // Rates 1 to 7 and scores -3 to 3: run 3 is the middle point of both.
  await page.mouse.move(...await at('score by fit/rate', 0.5, 0.5))
  await expect(tooltip).toContainText('rt-run-3 (baseline)')
  await expect(tooltip).toContainText('score0')
  await expect(page.getByRole('region', { name: 'Effect of fit/rate' })).toContainText('1 without both values.')
  await page.mouse.move(...await at('score by run', 0.55, 0.5 / 6))
  await expect(tooltip).toContainText('rt-run-6')
  await page.mouse.click(...await at('score by run', 0.55, 0.5 / 6))
  await expect(page.locator('.side-panel-panel')).toContainText('chart-run-6')
})

test('charts are arranged for everybody, never over what somebody else saved, and go back to the default', async ({ page, context }) => {
  const name = `board / 100% ${Date.now()}`
  const started = '2026-10-21T00:00:00Z'
  const runAt = (url: string) => Number(new URL(url).pathname.match(/board-run-(\d)/)![1])
  const runs = [0, 1, 2]
  await context.route(url => url.pathname === `${projectBase}/runs` && url.searchParams.get('experiment') === name, route => answerList(route, runs.map(i => ({
      id: `board-run-${i}`, status: 'success', started_at: started, pipeline_name: 'fit',
      step_inputs: { fit: { defaults: { rate: 1 }, effective: { rate: i + 1 } } },
    }))))
  await mockLatestMetrics(context, projectBase, () => runs.map(i => `board-run-${i}`), i => [{ step_name: 'fit', key: 'loss', value: 3 - i }])
  await context.route(`**${projectBase}/runs/board-run-*/metrics?*`, route => route.fulfill({
    json: [0, 1, 2].map(n => ({ step_name: 'fit', key: 'loss', value: 5 - n - runAt(route.request().url()), ts: `2026-10-21T00:00:00.${n * 2}00Z` })),
  }))
  const url = `${uiBase}/experiments/${encodeURIComponent(name)}/compare`
  const panels = (on = page) => on.locator('.react-grid-item section').evaluateAll(all => all.map(el => el.getAttribute('aria-label')))
  await page.goto(url)

  // Editing starts from the charts the page shows.
  await page.getByRole('button', { name: 'Edit Charts' }).click()
  await expect.poll(() => panels()).toEqual(['loss', 'loss over records', 'loss by fit/rate'])
  await page.getByRole('region', { name: 'loss', exact: true }).getByRole('button', { name: 'Remove Chart' }).click()
  await expect.poll(() => panels()).toEqual(['loss over records', 'loss by fit/rate'])

  const dialog = page.getByRole('dialog')
  const choose = async (field: string, option: string) => {
    await dialog.getByLabel(field, { exact: true }).click()
    await page.getByRole('option', { name: option }).click()
  }
  // A chart that is not added in the end leaves nothing behind.
  await page.getByRole('button', { name: 'Add Chart' }).click()
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect.poll(() => panels()).toHaveLength(2)
  await page.getByRole('button', { name: 'Add Chart' }).click()
  await choose('Type', 'Scatter: a Point per Run')
  await choose('Vertical Axis', 'loss')
  await choose('Horizontal Axis', 'Metric loss')
  await dialog.getByLabel('Title').fill('Loss twice')
  await expect(dialog.getByRole('img', { name: 'loss by loss' })).toBeVisible()
  await dialog.getByRole('button', { name: 'Add Chart' }).click()
  await page.getByRole('region', { name: 'loss over records' }).getByRole('button', { name: 'Edit Chart' }).click()
  await choose('Horizontal Axis', 'Elapsed Time')
  // All of 0.4 seconds is left of record 1: with the range of the other axis there would be no line.
  await expect.poll(() => dialog.locator('canvas').evaluate(canvas => {
    const { data } = canvas.getContext('2d')!.getImageData(0, 0, canvas.width, canvas.height)
    let colored = 0
    for (let i = 0; i < data.length; i += 4) {
      const rgb = [data[i], data[i + 1], data[i + 2]]
      if (data[i + 3] > 200 && Math.max(...rgb) - Math.min(...rgb) > 80) colored++
    }
    return colored
  })).toBeGreaterThan(500)
  await dialog.getByRole('button', { name: 'Save Chart' }).click()
  const curve = page.getByRole('region', { name: 'loss over time' })
  await expect(curve.getByRole('img', { name: 'loss by time' }).locator('canvas')).toBeVisible()

  // Pressed on its drawing, the curve moves to the other half.
  await curve.scrollIntoViewIfNeeded()
  const from = (await curve.boundingBox())!
  const [x, y] = [from.x + 150, from.y + 150]
  await page.mouse.move(x, y)
  await page.mouse.down()
  const other = (await page.getByRole('region', { name: 'loss by fit/rate' }).boundingBox())!
  await page.mouse.move(x + (other.x < from.x ? -from.width : from.width), y, { steps: 10 })
  await page.mouse.up()
  await expect.poll(async () => Math.abs((await curve.boundingBox())!.x - from.x) > from.width / 2).toBe(true)

  // Another person opens the page, and both save.
  const second = await context.newPage()
  await second.goto(url)
  await second.getByRole('button', { name: 'Edit Charts' }).click()
  await expect.poll(() => panels(second)).toHaveLength(3)
  await page.getByRole('button', { name: 'Save Charts' }).click()
  await expect(page.getByRole('button', { name: 'Edit Charts' })).toBeVisible()
  await second.getByRole('button', { name: 'Save Charts' }).click()
  await expect(second.getByRole('alertdialog')).toContainText('Somebody else changed the page')
  await second.getByRole('button', { name: 'Cancel' }).last().click()
  await expect(second.getByRole('button', { name: 'Save Charts' })).toBeVisible()
  await page.reload()
  await expect.poll(async () => (await panels()).toSorted()).toEqual(['Loss twice', 'loss by fit/rate', 'loss over time'])
  await expect.poll(async () => Math.abs((await curve.boundingBox())!.x - from.x) > from.width / 2).toBe(true)
  // Replacing the charts keeps the description somebody wrote meanwhile.
  const pageOf = `${projectBase}/experiment-charts/${encodeURIComponent(name)}`
  const theirs = await (await page.request.get(pageOf)).json() as object
  expect((await page.request.put(pageOf, { data: { ...theirs, description: 'Written meanwhile' } })).ok()).toBe(true)
  await second.getByRole('button', { name: 'Save Charts' }).click()
  await second.getByRole('button', { name: 'Replace Arrangement' }).click()
  await expect(second.getByRole('button', { name: 'Edit Charts' })).toBeVisible()
  expect(await (await page.request.get(pageOf)).json()).toMatchObject({ description: 'Written meanwhile' })
  await second.close()
  await page.reload()
  await expect.poll(async () => (await panels()).toSorted()).toEqual(['loss', 'loss by fit/rate', 'loss over records'])

  // A run that joins does not draw the board anew, though its metrics are still being read.
  await page.locator('.react-grid-layout').evaluate(el => el.setAttribute('data-kept', ''))
  let answer = () => {}
  const held = new Promise<void>(resolve => { answer = resolve })
  await page.route(`**${projectBase}/runs/metrics/latest?*`, async route => { await held; await route.fallback() })
  runs.push(3)
  await expect(page.getByLabel('Data grid').getByText('Loading…').first()).toBeVisible({ timeout: 30_000 })
  await expect(page.locator('.react-grid-layout[data-kept]')).toBeVisible()
  answer()
  await expect(page.getByLabel('Data grid').getByText('Loading…')).toHaveCount(0)
  await expect(page.locator('.react-grid-layout[data-kept]')).toBeVisible()

  // The default ones, with the page's own axis fields, stay one press away.
  await page.getByRole('button', { name: 'Show Default Charts' }).click()
  await expect(page.locator('#effect-metric')).toBeVisible()
  await page.getByRole('button', { name: 'Edit Charts' }).click()
  await page.getByRole('button', { name: 'Reset to Default' }).click()
  await page.getByRole('button', { name: 'Delete Arrangement' }).click()
  await expect(page.locator('#effect-metric')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Show Arranged Charts' })).toHaveCount(0)
})

test('what the pipeline says of its metrics is on the page, and several are drawn in one chart', async ({ page }) => {
  const name = `quality ${Date.now()}`
  const started = '2026-10-21T00:00:00Z'
  const metric_definitions = [
    { name: 'recall', label: 'Found', description: 'Share of the defects found.', unit: 'percentunit', goal: 'lowest' },
    { name: 'missed', label: 'Missed', unit: 'percentunit' },
    { name: 'checked', label: 'Checked', unit: '건' },
  ]
  await page.route(url => url.pathname === `${projectBase}/runs` && url.searchParams.get('experiment') === name, route => answerList(route, [0, 1, 2].map(i => ({
      id: `quality-run-${i}`, status: 'success', started_at: started, pipeline_name: 'fit',
      // Only the newest run knows the units.
      ...(i === 0 ? { metric_definitions } : {}),
      step_inputs: { fit: { defaults: { rate: 1 }, effective: { rate: i + 1 } } },
    }))))
  await mockLatestMetrics(page, projectBase, () => [0, 1, 2].map(i => `quality-run-${i}`), i => {
    const values: [string, number][] = [['accuracy', 0.5], ['checked', 1200 + i], ['recall', 0.9 + i / 50], ...(i === 2 ? [] : [['missed', 0.1 - i / 50] as [string, number]])]
    return values.map(([key, value]) => ({ step_name: 'fit', key, value }))
  })
  await page.route(`**${projectBase}/runs/quality-run-*/metrics?*`, route => route.fulfill({ json: [] }))
  await page.goto(`${uiBase}/experiments/${encodeURIComponent(name)}/compare`)

  const table = page.getByLabel('Data grid')
  await expect(table.getByText('92%', { exact: true })).toBeVisible()
  await expect(table.getByText('1201건', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: /^Baseline / }).first().click()
  await expect(table.getByText('Δ +2%p', { exact: true })).toBeVisible()
  // In the order declared, then the others.
  const cards = page.locator('section[aria-label]')
  expect((await cards.evaluateAll(all => all.map(el => el.getAttribute('aria-label')))).slice(0, 4)).toEqual(['Found', 'Missed', 'Checked', 'accuracy'])
  const found = page.getByRole('region', { name: 'Found', exact: true })
  await expect(found).toContainText('Share of the defects found.')
  // Declared, though the name says otherwise.
  await expect(found.getByRole('button', { name: 'Lowest Is Best' })).toHaveCount(1)

  await page.getByRole('button', { name: 'Edit Charts' }).click()
  await page.getByRole('button', { name: 'Add Chart' }).click()
  const dialog = page.getByRole('dialog')
  const choose = async (field: string, option: string) => {
    await dialog.getByLabel(field, { exact: true }).click()
    await page.getByRole('option', { name: option }).click()
  }
  await choose('Type', 'Stacked Bars: Several Metrics')
  await choose('Add Metric', 'Checked')
  await choose('Add Metric', 'Missed')
  await dialog.getByRole('button', { name: 'Remove Checked' }).click()
  await dialog.getByRole('button', { name: 'Move Missed Up' }).click()
  await expect(dialog.getByRole('list', { name: 'Metrics' }).getByRole('listitem')).toHaveText(['Missed', 'Found'])
  await expect(dialog.getByText('1 without some of the values, which are left out.')).toBeVisible()
  await dialog.getByRole('button', { name: 'Add Chart' }).click()
  await page.getByRole('button', { name: 'Save Charts' }).click()
  await expect(page.getByRole('button', { name: 'Edit Charts' })).toBeVisible()
  await page.reload()

  const stacked = page.getByRole('region', { name: 'Missed, Found', exact: true })
  const plot = stacked.getByRole('img', { name: 'Missed, Found by run' }).locator('.u-over')
  const tooltip = page.locator('[popover]')
  await expect(async () => { // the chart is drawn anew while the page loads
    await plot.scrollIntoViewIfNeeded()
    // The runs stand as in the table: the third at the bottom, where Missed has no value.
    const box = (await plot.boundingBox())!
    await page.mouse.move(box.x + box.width * 0.4, box.y + box.height * 5 / 6)
    await expect(tooltip).toContainText('Missed—', { timeout: 1000 })
  }).toPass()
  await expect(tooltip).toContainText('Found94%')
  const toggle = stacked.getByRole('button', { name: 'Show Missed' })
  await toggle.click()
  await expect(toggle).toHaveAttribute('aria-pressed', 'false')
})

test('a file of every run is drawn, and a run that cannot be says why', async ({ page }) => {
  const name = `tables ${Date.now()}`
  const runAt = (url: string) => Number(new URL(url).pathname.match(/table-run-(\d)/)![1])
  await page.route(url => url.pathname === `${projectBase}/runs` && url.searchParams.get('experiment') === name, route => answerList(route, [0, 1, 2, 3].map(i => ({ id: `table-run-${i}`, name: `try-${i}`, status: 'success', started_at: '2026-10-21T00:00:00Z', pipeline_name: 'check' }))))
  await mockLatestMetrics(page, projectBase, () => [], () => [])
  await page.route(`**${projectBase}/runs/table-run-*/metrics**`, route => route.fulfill({ json: [] }))
  await page.route(`**${projectBase}/runs/table-run-*/artifacts`, route => route.fulfill({
    json: [{ step: 'check', artifacts: [{ name: 'report', files: [{ path: 'by kind.csv', size: 9 }, { path: 'w.bin', size: 9 }] }] }],
  }))
  let read = 0
  await page.route(`**${projectBase}/runs/table-run-*/tables/check/report/by%20kind.csv`, route => {
    read++
    const run = runAt(route.request().url())
    if (run === 2) return route.fulfill({ status: 413, json: { error: 'the table is too large: at most 50000 rows are read', code: 'x', retryable: false } })
    return route.fulfill({ json: {
      path: 'check/report/by kind.csv',
      columns: [{ name: run === 1 ? 'sort' : 'kind', type: 'text' }, { name: 'result', type: 'text' }, { name: 'count', type: 'number' }],
      rows: [['dent', 'found', 8 + run], ['dent', 'missed', 4], ['stain', 'found', 5]],
    } })
  })
  await page.goto(`${uiBase}/experiments/${encodeURIComponent(name)}/compare?baseline=table-run-3`)
  await expect(page.getByText('No run has recorded a metric yet.')).toBeVisible()
  expect(read).toBe(0)

  await page.getByRole('button', { name: 'Edit Charts' }).click()
  await page.getByRole('button', { name: 'Add Chart' }).click()
  const dialog = page.getByRole('dialog')
  // Without a metric a new chart is the table, the baseline first and the others against it.
  await expect(dialog.getByRole('listitem').first()).toContainText('try-3Baseline')
  await expect(dialog.getByRole('listitem', { name: 'try-0' })).toContainText('8Δ -3')
  await expect(dialog.getByRole('listitem', { name: 'try-2' })).toContainText('the table is too large')
  const choose = async (field: string, option: string) => {
    await dialog.getByLabel(field, { exact: true }).click()
    await page.getByRole('option', { name: option }).click()
  }
  await dialog.getByLabel('Type', { exact: true }).click()
  // There is neither a time nor a second number for a line.
  await expect(page.getByRole('option')).toHaveText([/^Stacked/, /^Grouped/, /^Histogram/, /^Pie/, /^Table/])
  await page.getByRole('option', { name: 'Stacked Bars' }).click()
  await expect(dialog.getByRole('listitem', { name: 'try-0' })).toContainText('Several rows have dent')
  await choose('Split By', 'result')
  await expect(dialog.getByRole('listitem', { name: 'try-0' }).locator('canvas')).toBeVisible()
  await expect(dialog.getByRole('listitem', { name: 'try-1' })).toContainText('The table has no column kind.')
  await dialog.getByRole('button', { name: 'Add Chart' }).click()
  await page.getByRole('button', { name: 'Save Charts' }).click()

  await page.reload()
  const chart = page.getByRole('region', { name: 'count by kind and result (by kind.csv)' })
  await expect(chart.locator('canvas')).toHaveCount(2)
  await chart.getByRole('button', { name: 'try-0' }).click()
  await expect(page.locator('.side-panel-panel')).toBeVisible()
})

test('a chart with more bars than its box has room for shows that it scrolls', async ({ page }) => {
  const name = `low ${Date.now()}`
  const ids = [0, 1, 2, 3].map(i => `low-run-${i}`)
  await page.route(url => url.pathname === `${projectBase}/runs` && url.searchParams.get('experiment') === name, route => answerList(route, ids.map((id, i) => ({ id, name: `try-${i}`, status: 'success', started_at: '2026-10-21T00:00:00Z', pipeline_name: 'check' }))))
  await mockLatestMetrics(page, projectBase, () => [], () => [])
  await page.route(`**${projectBase}/runs/low-run-*/metrics**`, route => route.fulfill({ json: [] }))
  await page.route(`**${projectBase}/runs/low-run-*/tables/check/report/k.csv`, route => route.fulfill({ json: {
    path: 'check/report/k.csv', columns: [{ name: 'kind', type: 'text' }, { name: 'count', type: 'number' }],
    rows: Array.from({ length: 16 }, (_, i) => [`kind-${i + 1}`, 20 - i]),
  } }))
  // The height agents are told shows every category: a row for each and 4 more.
  const charts = [['Low', 0, 11], ['High', 11, 20]].map(([title, y, h]) => ({
    id: title, title, type: 'stacked', file: 'check/report/k.csv', x: 'column:kind', y: ['column:count'], layout: { x: 0, y, w: 12, h },
  }))
  const saved = await page.request.put(`${projectBase}/experiment-charts/${encodeURIComponent(name)}`, { data: { description: '', revision: '', charts } })
  expect(saved.ok(), await saved.text()).toBe(true)
  await page.goto(`${uiBase}/experiments/${encodeURIComponent(name)}/compare`)
  const scrolls = async (title: string) => {
    const chart = page.getByRole('region', { name: title, exact: true })
    await expect(chart.locator('canvas')).toHaveCount(4)
    return page.evaluate(`(() => {
      const box = document.querySelector('section[aria-label="${title}"] .chart-scroll')
      return box.scrollHeight > box.clientHeight && getComputedStyle(box, '::-webkit-scrollbar').width
    })()`)
  }
  expect(await scrolls('Low')).toBe('8px')
  expect(await scrolls('High')).toBe(false)
})

test('a file of every run stands side by side, read only when it is chosen, and nothing in it runs', async ({ page }) => {
  const name = `outputs ${Date.now()}`
  const runAt = (url: string) => Number(new URL(url).pathname.match(/output-run-(\d)/)![1])
  const saved: unknown[] = []
  await page.route(url => url.pathname === `${projectBase}/runs` && url.searchParams.get('experiment') === name, route => answerList(route, [0, 1, 2, 3].map(i => ({ id: `output-run-${i}`, name: `try-${i}`, status: 'success', started_at: '2026-10-21T00:00:00Z', pipeline_name: 'check' }))))
  await mockLatestMetrics(page, projectBase, () => [], () => [])
  await page.route(`**${projectBase}/runs/output-run-*/metrics**`, route => route.fulfill({ json: [] }))
  await page.route(`**${projectBase}/runs/output-run-*/artifacts`, route => {
    const run = runAt(route.request().url())
    const files = [{ path: 'plot.svg', size: run === 2 ? 11 * 1024 * 1024 : 200 }, { path: 'run.ipynb', size: 200 }, { path: 'report.html', size: 9 }]
    return route.fulfill({ json: [{ step: 'check', artifacts: [{ name: 'report', files: run === 1 ? files.slice(1) : files }] }] })
  })
  const read: string[] = []
  await page.route(`**${projectBase}/runs/output-run-*/artifacts/check/report/*`, route => {
    const url = route.request().url()
    read.push(url)
    if (url.endsWith('.svg')) {
      return route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><script>window.top.ran = true</script><rect width="40" height="20"/></svg>' })
    }
    const cell = (tags: string[], text: string) => ({ cell_type: 'code', metadata: { tags }, source: 'x', outputs: [{ output_type: 'stream', name: 'stdout', text }] })
    return route.fulfill({ json: { nbformat: 4, nbformat_minor: 4, metadata: {}, cells: [cell([], 'a long log'), cell(runAt(url) === 0 ? [] : ['compare'], `found ${runAt(url)}`)] } })
  })
  await page.goto(`${uiBase}/experiments/${encodeURIComponent(name)}/compare?baseline=output-run-3`)
  const file = page.getByLabel('File', { exact: true })
  await file.click()
  await expect(page.getByRole('option')).toHaveText(['check/report/run.ipynb', 'check/report/plot.svg (3 of 4 runs)'])
  // The names differ at their end, so none is cut off.
  await expect.poll(() => page.getByRole('listbox').evaluate(list => list.scrollWidth - list.clientWidth)).toBe(0)
  expect(read).toEqual([])
  await page.getByRole('option', { name: 'plot.svg' }).click()

  const part = (run: number) => page.getByRole('listitem', { name: `try-${run}` })
  await expect(page.getByRole('listitem').filter({ hasText: 'try-' }).first()).toContainText('try-3Baseline')
  await expect(part(1)).toContainText('The run has no file check/report/plot.svg.')
  await expect(part(2)).toContainText('limited to files up to')
  await expect.poll(() => part(0).getByRole('img').evaluate(img => (img as unknown as { naturalWidth: number }).naturalWidth)).toBe(40)
  expect(read).toHaveLength(2)
  expect(await page.evaluate(() => 'ran' in globalThis)).toBe(false)
  await part(0).getByRole('button', { name: 'Enlarge' }).click()
  await expect(page.getByRole('dialog').getByRole('img')).toBeVisible()
  await page.keyboard.press('Escape')

  // The address keeps the choice; of a notebook only the tagged cells are shown.
  await page.reload()
  await expect(part(0).getByRole('img')).toBeVisible()
  await file.click()
  await page.getByRole('option', { name: 'run.ipynb' }).click()
  await expect(part(1)).toContainText('found 1')
  await expect(part(1)).not.toContainText('a long log')
  await expect(part(0)).toContainText('No cell of this notebook has the tag compare.')

  // As a chart it stays for everybody.
  await page.route(`**${projectBase}/experiment-charts/**`, route => {
    if (route.request().method() !== 'PUT') return route.fallback()
    saved.push(...route.request().postDataJSON().charts)
    return route.fallback()
  })
  await page.getByRole('button', { name: 'Edit Charts' }).click()
  await page.getByRole('button', { name: 'Add Chart' }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Add Chart' }).click()
  await page.getByRole('button', { name: 'Save Charts' }).click()
  await expect(page.getByRole('region', { name: 'run.ipynb' })).toContainText('found 3')
  expect(saved).toMatchObject([{ type: 'output', file: 'check/report/run.ipynb', y: [] }])
})

test('an experiment has a description, and its page goes to another experiment as a file', async ({ page }) => {
  const name = `page ${Date.now()}`
  const other = `${name} / copy`
  await page.route(url => url.pathname === `${projectBase}/runs` && url.searchParams.has('experiment'), route => answerList(route, [0, 1].map(i => ({ id: `page-run-${i}`, name: `try-${i}`, status: 'success', started_at: '2026-10-21T00:00:00Z', pipeline_name: 'fit' }))))
  await mockLatestMetrics(page, projectBase, () => ['page-run-0', 'page-run-1'], () => [{ step_name: 'fit', key: 'loss', value: 2 }])
  await page.route(`**${projectBase}/runs/page-run-*/metrics**`, route => route.fulfill({ json: [{ step_name: 'fit', key: 'loss', value: 2 }] }))
  await page.route(`**${projectBase}/runs/page-run-*/artifacts`, route => route.fulfill({ json: [] }))
  const open = (experiment: string) => page.goto(`${uiBase}/experiments/${encodeURIComponent(experiment)}/compare`)
  const stored = async (experiment: string) => {
    const answer = await page.request.get(`${projectBase}/experiment-charts/${encodeURIComponent(experiment)}`)
    return answer.ok() ? await answer.json() as { description?: string; charts?: { id: string }[] } : null
  }
  const describe = async (button: string, text: string) => {
    await page.getByRole('button', { name: button }).click()
    await page.getByRole('dialog').getByLabel('Description', { exact: true }).fill(text)
    await page.getByRole('dialog').getByRole('button', { name: 'Save Description' }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
  }

  // A description leaves the default charts as they are.
  await open(name)
  await describe('Add Description', 'Why we ran it\n<b>two</b> lines')
  await expect(page.getByText('<b>two</b> lines')).toBeVisible()
  expect((await stored(name))!.charts).toBeUndefined()
  await expect(page.getByRole('button', { name: 'Show Default Charts' })).toHaveCount(0)

  // The file has the charts the page shows.
  const download = page.waitForEvent('download')
  await page.getByRole('button', { name: 'Export' }).click()
  const file = await download
  expect(file.suggestedFilename()).toBe(`${name}.json`)
  const exported = JSON.parse(await readFile(await file.path(), 'utf8')) as { charts: Record<string, unknown>[] }
  expect(exported).toMatchObject({ version: 1, experiment: name, description: 'Why we ran it\n<b>two</b> lines', charts: [{ type: 'bars', y: ['metric:fit/loss'] }] })

  // Elsewhere some of what it names may be missing: that is said in its place, and nothing else fails.
  const layout = { x: 0, y: 20, w: 6, h: 8 }
  exported.charts.push(
    { id: 'gone-metric', type: 'bars', y: ['metric:gone/score'], layout },
    { id: 'gone-axis', type: 'scatter', y: ['metric:fit/loss'], x: 'param:gone/rate', layout: { ...layout, x: 6 } },
    { id: 'gone-table', type: 'stacked', file: 'gone/out/a.csv', x: 'column:kind', y: ['column:count'], layout: { ...layout, y: 30 } },
    { id: 'gone-picture', type: 'output', file: 'gone/out/a.png', y: [], layout: { ...layout, x: 6, y: 30 } },
  )
  const upload = (content: string) => page.getByLabel('File to Import').setInputFiles({ name: 'page.json', mimeType: 'application/json', buffer: Buffer.from(content) })
  await open(other)
  await expect(page.getByRole('button', { name: 'Import' })).toBeEnabled()
  await upload('{"version":1,"charts":[{}]}')
  await expect(page.getByRole('alert')).toContainText('Failed to import page.json: charts.0.id')
  await upload(JSON.stringify(exported))
  await expect(page.getByText('<b>two</b> lines')).toBeVisible()
  await expect(page.locator('.react-grid-item section')).toHaveCount(5)
  expect(await stored(other)).toBeNull()
  await page.getByRole('button', { name: 'Save Charts' }).click()
  await expect(page.getByRole('button', { name: 'Edit Charts' })).toBeVisible()
  await page.reload()
  await expect(page.locator('.react-grid-item section')).toHaveCount(5)
  await expect(page.locator('.react-grid-item').filter({ hasText: 'The run has no file gone/out/a.png.' })).toHaveCount(1)
  await expect(page.getByRole('region', { name: 'loss', exact: true }).locator('canvas').first()).toBeVisible()

  // Changing one keeps the other.
  await describe('Edit Description', 'Another reason')
  expect((await stored(other))!.charts).toHaveLength(5)

  // What somebody else saved while the dialog was open stays, also when the page has read it by then.
  await page.getByRole('button', { name: 'Edit Description' }).click()
  await page.getByRole('dialog').getByLabel('Description', { exact: true }).fill('Mine')
  const theirs = await stored(other)
  expect((await page.request.put(`${projectBase}/experiment-charts/${encodeURIComponent(other)}`, { data: { ...theirs, description: 'Theirs' } })).ok()).toBe(true)
  await page.evaluate("window.dispatchEvent(new Event('visibilitychange'))")
  await expect(page.getByText('Theirs')).toHaveCount(1)
  await page.getByRole('dialog').getByRole('button', { name: 'Save Description' }).click()
  await expect(page.getByRole('dialog')).toContainText('somebody else changed the page')
  expect((await stored(other))!.description).toBe('Theirs')
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click()
  await page.getByRole('button', { name: 'Edit Charts' }).click()
  await page.getByRole('button', { name: 'Reset to Default' }).click()
  await page.getByRole('button', { name: 'Delete Arrangement' }).click()
  await expect(page.getByRole('button', { name: 'Show Default Charts' })).toHaveCount(0)
  await expect(page.getByText('Theirs')).toBeVisible()
  expect(await stored(other)).toMatchObject({ description: 'Theirs' })
  expect((await stored(other))!.charts).toBeUndefined()
})
