import { expect, test, type APIRequestContext } from '@playwright/test'

// Backfill of a cron schedule from the UI: the action is on cron schedules
// only (row actions, detail panel, detail page), the dialog takes From/To in
// local time, creates one run per cron tick in the range (both ends
// included) and reports how many it created.

const backend = 'http://127.0.0.1:18080'
const projectID = 'e2e'
const api = `${backend}/api/projects/${projectID}`
const uiBase = `/ui/projects/${projectID}`

// Local time is UTC here, so the hourly cron below fires at 10:00, 11:00 and
// 12:00 of the entered range whatever the machine's zone.
test.use({ timezoneId: 'UTC' })

async function ok(res: Awaited<ReturnType<APIRequestContext['get']>>) {
  expect(res.ok(), `${res.url()} → ${res.status()} ${await res.text()}`).toBeTruthy()
  return res
}

async function createSchedule(request: APIRequestContext, name: string, data: Record<string, unknown>): Promise<string> {
  const res = await ok(await request.post(`${api}/schedules`, {
    data: {
      name,
      yaml: `apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: ${name}\nspec:\n  steps:\n    - name: hi\n      run:\n        command: [echo, hi]\n`,
      ...data,
    },
  }))
  return ((await res.json()) as { schedule_id: string }).schedule_id
}

test('backfill a cron schedule from its detail panel', async ({ page, request }) => {
  const suffix = `${Date.now()}`
  const cronName = `backfill-cron-${suffix}`
  const onceName = `backfill-once-${suffix}`
  const cronID = await createSchedule(request, cronName, { type: 'cron', cron: '0 * * * *' })
  await createSchedule(request, onceName, { type: 'once', run_at: '2099-01-01T00:00:00Z' })

  await page.goto(`${uiBase}/schedules`)
  // Row actions: Backfill on the cron schedule only.
  const cronRow = page.getByRole('row').filter({ hasText: cronName })
  const onceRow = page.getByRole('row').filter({ hasText: onceName })
  await expect(cronRow.getByRole('button', { name: 'Backfill', exact: true })).toBeVisible()
  await expect(onceRow).toBeVisible()
  await expect(onceRow.getByRole('button', { name: 'Backfill', exact: true })).toHaveCount(0)

  await page.getByText(cronName, { exact: true }).first().click()
  const panel = page.locator('.side-panel-panel')
  await expect(panel.getByText(cronName).first()).toBeVisible()
  await panel.getByRole('button', { name: 'Backfill', exact: true }).click()

  const dialog = page.getByRole('dialog').filter({ hasText: 'Backfill Schedule' })
  await expect(dialog).toBeVisible()
  // A range that ends before it starts is refused in the form.
  await dialog.getByLabel('From').fill('2026-05-29T12:00')
  await dialog.getByLabel('To').fill('2026-05-29T10:00')
  await dialog.getByRole('button', { name: 'Create Runs', exact: true }).click()
  await expect(dialog.getByText('End time must not be before the start time.')).toBeVisible()

  // A range over the limit is refused by the server, which says why.
  await dialog.getByLabel('From').fill('2026-01-01T00:00')
  await dialog.getByLabel('To').fill('2026-05-29T12:00')
  await dialog.getByRole('button', { name: 'Create Runs', exact: true }).click()
  await expect(dialog.getByText('backfill range creates more than 1000 runs; choose a shorter one')).toBeVisible()

  await dialog.getByLabel('From').fill('2026-05-29T10:00')
  await dialog.getByLabel('To').fill('2026-05-29T12:00')
  await dialog.getByRole('button', { name: 'Create Runs', exact: true }).click()
  await expect(dialog.getByText(`Created 3 runs for "${cronName}".`)).toBeVisible()

  const runs = await ok(await request.get(`${api}/runs?schedule_id=${encodeURIComponent(cronID)}`))
  const scheduled = ((await runs.json()) as { scheduled_at?: string }[]).map(r => r.scheduled_at).sort()
  expect(scheduled).toEqual([
    '2026-05-29T10:00:00Z',
    '2026-05-29T11:00:00Z',
    '2026-05-29T12:00:00Z',
  ])

  // The link leads to the schedule's own runs.
  await dialog.getByRole('link', { name: 'View Schedule Runs →' }).click()
  await expect(page).toHaveURL(new RegExp(`/schedules/${cronID}$`))
  await expect(page.getByRole('heading', { name: cronName, level: 1 })).toBeVisible()
  await expect(page.locator('dt', { hasText: 'Total Runs' }).locator('xpath=following-sibling::dd')).toHaveText('3')
  // Each run names the tick it covers.
  for (const tick of ['5/29/2026, 10:00:00 AM', '5/29/2026, 11:00:00 AM', '5/29/2026, 12:00:00 PM']) {
    await expect(page.getByRole('row').filter({ hasText: tick })).toHaveCount(1)
  }

  // A disabled cron schedule has no next run; its last run is a dash already.
  await page.goto(`${uiBase}/schedules`)
  const dashes = cronRow.getByText('—', { exact: true })
  await expect(dashes).toHaveCount(1)
  await cronRow.getByRole('button', { name: 'Disable', exact: true }).click()
  await expect(dashes).toHaveCount(2)
})
