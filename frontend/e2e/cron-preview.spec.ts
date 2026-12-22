import { expect, test, type Page } from '@playwright/test'

// The next runs of a cron expression, computed by the server and shown under
// every input that takes one: in the viewer's zone with UTC beside it, or the
// server's refusal as the field's error.

const backend = 'http://127.0.0.1:18080'
const projectID = 'e2e'
const api = `${backend}/api/projects/${projectID}`
const uiBase = `/ui/projects/${projectID}`

test.use({ timezoneId: 'Asia/Seoul', locale: 'en-US' })

const nextRuns = (page: Page) => page.getByRole('list', { name: 'Next runs, in your local time and UTC' }).getByRole('listitem')

test('the deploy form previews the expression as it is typed', async ({ page, request }) => {
  const submitted = await request.post(`${api}/pipeline-templates`, {
    data: {
      yaml: `apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: cron-preview-${Date.now()}\nspec:\n  steps:\n    - name: hi\n      run:\n        command: [echo, hi]\n`,
    },
  })
  expect(submitted.ok(), await submitted.text()).toBeTruthy()
  const { id } = await submitted.json() as { id: string }
  await page.goto(`${uiBase}/pipelines/${id}/deploy`)

  // 02:00 UTC is 11:00 in Seoul on the same day.
  await expect(nextRuns(page)).toHaveCount(5)
  for (const run of await nextRuns(page).all()) {
    await expect(run).toHaveText(/^(\S+), 11:00:00 AM\s*\1, 2:00:00 AM UTC$/)
  }

  const input = page.getByLabel('Cron Expression')
  const asked: string[] = []
  page.on('request', r => {
    const url = new URL(r.url())
    if (url.pathname.endsWith('/schedules/next-runs')) asked.push(url.searchParams.get('cron') ?? '')
  })
  await input.fill('')
  await input.pressSequentially('30 4 1 1 *')
  await expect(nextRuns(page).first()).toHaveText(/^1\/1\/\d+, 1:30:00 PM\s*1\/1\/\d+, 4:30:00 AM UTC$/)
  expect(asked).toEqual(['30 4 1 1 *'])

  // Refused by the server, before and on submit: not an expression, and one
  // that never fires.
  for (const cron of ['61 * * * *', '0 0 31 2 *']) {
    await input.fill(cron)
    await expect(page.getByText(/invalid cron expression/i)).toHaveCount(1)
    await expect(nextRuns(page)).toHaveCount(0)
  }
  await page.getByRole('button', { name: 'Create Schedule', exact: true }).click()
  await expect(page.getByText(/invalid cron expression/i)).toHaveCount(2)

  await input.fill('0 2 * * *')
  await expect(nextRuns(page)).toHaveCount(5)
  await page.getByRole('button', { name: 'Create Schedule', exact: true }).click()
  await expect(page).toHaveURL(/\/schedules\/[^/]+$/)

  // Other specs count this project's pipelines.
  const scheduleID = new URL(page.url()).pathname.split('/').pop()
  expect((await request.delete(`${api}/schedules/${scheduleID}`)).ok()).toBeTruthy()
  expect((await request.delete(`${api}/pipeline-templates/${id}`)).ok()).toBeTruthy()
})

test('the schedule form previews its cron trigger', async ({ page }) => {
  await page.goto(`${uiBase}/schedules/new`)
  await page.getByRole('button', { name: /^Cron/ }).click()
  await expect(nextRuns(page)).toHaveCount(5)
  await expect(nextRuns(page).first()).toHaveText(/:00:00 [AP]M\s*.*:00:00 [AP]M UTC$/)
})
