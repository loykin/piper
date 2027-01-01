import { expect, test, type Page } from '@playwright/test'
import { answerList, mockLatestMetrics } from './mock'

const base = '/api/projects/e2e'
const question = (page: Page) => page.getByRole('alertdialog', { name: 'Leave without saving?' })

test('changed charts are not left without a question', async ({ page }) => {
  const name = `leave ${Date.now()}`
  await page.route(url => url.pathname === `${base}/runs` && url.searchParams.get('experiment') === name, route => answerList(route, [0, 1].map(i => ({ id: `leave-run-${i}`, name: `try-${i}`, status: 'success', started_at: '2026-10-21T00:00:00Z', pipeline_name: 'fit' }))))
  await mockLatestMetrics(page, base, () => ['leave-run-0', 'leave-run-1'], i => [{ step_name: 'fit', key: 'loss', value: 2 + i }, { step_name: 'fit', key: 'acc', value: 1 }])
  await page.route(`**${base}/runs/leave-run-*/metrics**`, route => route.fulfill({ json: [] }))
  await page.route(`**${base}/runs/leave-run-*/artifacts`, route => route.fulfill({ json: [] }))
  const address = `/ui/projects/e2e/experiments/${encodeURIComponent(name)}/compare`
  const edit = async () => {
    await page.goto(address)
    await page.getByRole('button', { name: 'Edit Charts' }).click()
    await expect(page.getByRole('button', { name: 'Save Charts' })).toBeEnabled()
  }
  const leave = () => page.getByRole('button', { name: 'Runs', exact: true }).first().click()

  // Nothing was changed, so nothing is asked.
  await edit()
  await leave()
  await expect(page).toHaveURL(/\/projects\/e2e\/runs/)

  await edit()
  await page.getByRole('button', { name: 'Remove Chart' }).first().click()
  // What is chosen on the page itself is no leaving.
  await page.getByRole('button', { name: /^Baseline/ }).first().click()
  await expect(page).toHaveURL(/baseline=/)
  await expect(question(page)).toHaveCount(0)
  await leave()
  await question(page).getByRole('button', { name: 'Keep Editing' }).click()
  await expect(page.getByRole('button', { name: 'Save Charts' })).toBeVisible()
  expect(new URL(page.url()).pathname).toBe(address)
  await leave()
  await question(page).getByRole('button', { name: 'Leave' }).click()
  await expect(page).toHaveURL(/\/projects\/e2e\/runs/)

  // Saved charts can be left.
  await edit()
  await page.getByRole('button', { name: 'Remove Chart' }).first().click()
  await page.getByRole('button', { name: 'Save Charts' }).click()
  await expect(page.getByRole('button', { name: 'Edit Charts' })).toBeVisible()
  await leave()
  await expect(page).toHaveURL(/\/projects\/e2e\/runs/)

  // The browser asks before a reload.
  await edit()
  await page.getByRole('button', { name: 'Remove Chart' }).first().click()
  const asked = page.waitForEvent('dialog')
  void page.reload().catch(() => undefined)
  const dialog = await asked
  expect(dialog.type()).toBe('beforeunload')
  await dialog.dismiss()
  await expect(page.getByRole('button', { name: 'Save Charts' })).toBeVisible()
})

test('a template is not left without a question, and its canvas keeps its room on a small screen', async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 768 })
  const name = `leave-${Date.now()}`
  await page.goto(`/ui/projects/e2e/pipelines/editor?source=none&name=${name}`)
  const palette = page.getByRole('button', { name: 'Command Task' })
  await palette.click()
  // The open task stands where the palette was.
  const canvas = page.locator('.react-flow')
  await expect(page.locator('aside:visible').filter({ hasText: 'Task Palette' })).toHaveCount(0)
  await expect.poll(async () => (await canvas.boundingBox())!.width).toBeGreaterThan(300)
  await page.getByRole('button', { name: 'Runs', exact: true }).first().click()
  await question(page).getByRole('button', { name: 'Keep Editing' }).click()
  await expect(canvas).toBeVisible()

  // Submitting it saves it.
  await page.getByRole('tab', { name: 'YAML' }).click()
  await page.locator('.cm-content[data-language=yaml]').fill(`apiVersion: piper/v1\nkind: Pipeline\nmetadata: {name: ${name}}\nspec: {steps: [{name: a, run: {command: [echo, hi]}}]}\n`)
  await page.getByRole('button', { name: 'Submit', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: /Submit|Create/ }).click()
  await expect(page).toHaveURL(new RegExp(`/pipelines\\?name=${name}`))
  await expect(question(page)).toHaveCount(0)
})
