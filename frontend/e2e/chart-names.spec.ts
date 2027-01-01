import { expect, test } from '@playwright/test'
/* eslint-disable no-restricted-syntax -- a chosen color is stored as #rrggbb */
import { answerList, mockLatestMetrics } from './mock'

const base = '/api/projects/e2e'

test('long names have room, a value has the color chosen for it, and a curve says what its run was given', async ({ page }) => {
  const name = `names ${Date.now()}`
  const ids = [0, 1, 2, 3, 4, 5, 6].map(i => `names-run-${i}`)
  await page.route(url => url.pathname === `${base}/runs` && url.searchParams.get('experiment') === name, route => answerList(route, ids.map((id, i) => ({
    id, status: 'success', started_at: '2026-10-21T00:00:00Z', pipeline_name: 'fit',
    step_inputs: { fit: { defaults: { rate: 1 }, effective: { rate: i + 1 } } },
  }))))
  await mockLatestMetrics(page, base, () => ids, i => [{ step_name: 'fit', key: 'loss', value: i }])
  await page.route(`**${base}/runs/names-run-*/metrics**`, route => route.fulfill({
    json: [0, 1, 2].map(n => ({ step_name: 'fit', key: 'loss', value: 5 - n, ts: `2026-10-21T00:00:0${n}Z` })),
  }))
  await page.route(`**${base}/runs/names-run-*/artifacts`, route => route.fulfill({ json: [] }))
  await page.route(`**${base}/runs/names-run-*/tables/fit/out/k.csv`, route => route.fulfill({ json: {
    path: 'fit/out/k.csv', columns: [{ name: 'kind', type: 'text' }, { name: 'result', type: 'text' }, { name: 'count', type: 'number' }],
    rows: ['scratch on the upper left corner', 'dent'].flatMap(kind => [[kind, 'ok', 8], [kind, 'missed', 4]]),
  } }))
  const charts = [
    { id: 'a', title: 'Kinds', type: 'stacked', file: 'fit/out/k.csv', x: 'column:kind', y: ['column:count'], series: 'column:result', layout: { x: 0, y: 0, w: 12, h: 11 } },
    { id: 'b', title: 'Curve', type: 'curve', y: ['metric:fit/loss'], x: 'record', layout: { x: 0, y: 11, w: 12, h: 11 } },
  ]
  const path = `${base}/experiment-charts/${encodeURIComponent(name)}`
  expect((await page.request.put(path, { data: { description: '', revision: '', charts } })).ok()).toBe(true)
  await page.goto(`/ui/projects/e2e/experiments/${encodeURIComponent(name)}/compare`)

  // The chart gives names half of its width: 32 letters need more than a sixth of the page.
  const kinds = page.getByRole('region', { name: 'Kinds', exact: true })
  await expect(kinds.locator('canvas')).toHaveCount(6)
  expect((await kinds.getByRole('listitem').first().boundingBox())!.width).toBeGreaterThan(400)

  const lines = page.getByRole('region', { name: 'Curve', exact: true }).getByRole('button', { name: /^Show / })
  await expect(lines).toHaveCount(7)
  await expect(lines.nth(1)).toContainText('fit/rate=2')
  const looks = await page.evaluate(`[...document.querySelectorAll('section[aria-label="Curve"] button[aria-pressed] > span:first-child')].map(line => line.getAttribute('style') + line.className)`) as string[]
  expect(new Set(looks).size).toBe(7)

  await page.getByRole('button', { name: 'Edit Charts' }).click()
  await page.getByRole('region', { name: 'Kinds', exact: true }).getByRole('button', { name: 'Edit Chart' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByLabel('Color of missed')).toHaveValue(/^#[0-9a-f]{6}$/)
  await dialog.getByLabel('Color of ok').fill('#00aa00')
  await dialog.getByRole('button', { name: 'Save Chart' }).click()
  await page.getByRole('button', { name: 'Save Charts' }).click()
  await expect(page.getByRole('button', { name: 'Edit Charts' })).toBeVisible()
  expect((await (await page.request.get(path)).json()).charts[0].colors).toEqual({ ok: '#00aa00' })
  await page.reload()
  await expect(kinds.getByRole('button', { name: 'Show ok' }).locator('span').first()).toHaveAttribute('style', /rgb\(0, 170, 0\)|#00aa00/)
})
