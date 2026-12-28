import { expect, test, type APIRequestContext } from '@playwright/test'

// Inline create (docs/playbooks/frontend/forms.md): the alert rule form
// creates its notification channel in a dialog over the form. The dialog
// offers only the kinds a rule can notify through, the rule keeps what was
// typed, and the new channel is listed and selected.

const backend = 'http://127.0.0.1:18080'
const projectID = 'e2e'
const api = `${backend}/api/projects/${projectID}`
const uiBase = `/ui/projects/${projectID}`

async function ok(res: Awaited<ReturnType<APIRequestContext['get']>>) {
  expect(res.ok(), `${res.url()} → ${res.status()} ${await res.text()}`).toBeTruthy()
  return res
}

test('an alert rule creates its channel inline and keeps its state', async ({ page, request }) => {
  const suffix = `${Date.now()}`
  const ruleName = `inline-rule-${suffix}`
  const channelName = `inline-hook-${suffix}`

  await page.goto(`${uiBase}/alert-rules/new`)
  await page.locator('#alert-name').fill(ruleName)
  // An event rule has no cooldown; a metric rule does, and the form says what it is for.
  await expect(page.locator('#alert-cooldown')).toHaveCount(0)
  await page.locator('#alert-source').click()
  await page.getByRole('option', { name: 'Metric', exact: true }).click()
  await page.locator('#metric-key').fill('accuracy')
  await page.locator('#alert-cooldown').fill('120')
  await expect(page.getByText(/further matches of this rule are not sent until this long has passed/)).toBeVisible()

  await page.getByRole('button', { name: /^(Create One|New Channel)$/ }).click()
  const dialog = page.getByRole('dialog').filter({ hasText: 'New Credential' })
  await expect(dialog).toBeVisible()

  // Only notification kinds, Slack preselected.
  await expect(dialog.getByRole('combobox', { name: 'Kind', exact: true })).toHaveText(/Slack/)
  await dialog.getByRole('combobox', { name: 'Kind', exact: true }).click()
  const options = page.getByRole('option')
  await expect(options).toHaveText(['Slack', 'Webhook'])
  await page.getByRole('option', { name: 'Webhook', exact: true }).click()

  await dialog.locator('#credential-name').fill(channelName)
  await dialog.getByLabel('Value 1').fill('https://hooks.example.com/piper')
  await dialog.getByRole('button', { name: 'Create Credential', exact: true }).click()
  await expect(dialog).toBeHidden()

  // Still on the rule form, with what was typed, and the channel selected.
  await expect(page).toHaveURL(/\/alert-rules\/new$/)
  await expect(page.locator('#alert-name')).toHaveValue(ruleName)
  await expect(page.locator('#alert-cooldown')).toHaveValue('120')
  await expect(page.getByRole('switch', { name: `Send notifications to ${channelName}` })).toBeChecked()

  await page.getByRole('button', { name: 'Create Alert Rule', exact: true }).click()
  await expect(page).toHaveURL(/\/alert-rules$/)

  const creds = await ok(await request.get(`${api}/credentials?limit=200`))
  expect((await creds.json() as { name: string; kind: string }[]).find(c => c.name === channelName)?.kind).toBe('webhook')
  const rules = await ok(await request.get(`${api}/alert-rules?limit=200`))
  const rule = (await rules.json() as { name: string; notify: string[]; cooldown_seconds: number }[]).find(r => r.name === ruleName)
  expect(rule?.notify).toEqual([channelName])
  expect(rule?.cooldown_seconds).toBe(120)
})

test('an event rule is created without a cooldown and shows none', async ({ page, request }) => {
  const suffix = `${Date.now()}`
  const channel = `event-hook-${suffix}`
  const ruleName = `event-rule-${suffix}`
  await ok(await request.post(`${api}/credentials`, {
    data: { name: channel, kind: 'webhook', data: { url: 'https://hooks.example.com/piper' } },
  }))
  await page.goto(`${uiBase}/alert-rules/new`)
  await page.locator('#alert-name').fill(ruleName)
  await page.getByRole('switch', { name: `Send notifications to ${channel}` }).click()
  await page.getByRole('button', { name: 'Create Alert Rule', exact: true }).click()
  await expect(page).toHaveURL(/\/alert-rules$/)
  const rules = await ok(await request.get(`${api}/alert-rules?limit=200`))
  const rule = (await rules.json() as { name: string }[]).find(r => r.name === ruleName)
  expect(rule).toBeTruthy()
  expect(rule).not.toHaveProperty('cooldown_seconds')

  await page.getByText(ruleName, { exact: true }).click()
  const panel = page.locator('.side-panel-panel')
  await expect(panel.getByText('Channels', { exact: true })).toBeVisible()
  await expect(panel.getByText('Cooldown', { exact: true })).toHaveCount(0)
})

test('a channel test that fails says why in its dialog', async ({ page, request }) => {
  const name = `unreachable-${Date.now()}`
  // A name that never resolves (RFC 2606).
  await ok(await request.post(`${api}/credentials`, { data: { name, kind: 'webhook', data: { url: 'https://receiver.invalid/hook' } } }))

  await page.goto(`${uiBase}/credentials`)
  await page.getByText(name, { exact: true }).click()
  await page.locator('.side-panel-panel').getByRole('button', { name: /^Test/ }).click()
  const dialog = page.getByRole('dialog').filter({ hasText: `Test ${name}` })
  await dialog.getByRole('button', { name: 'Test Credential', exact: true }).click()
  await expect(dialog.getByText('Failed', { exact: true })).toBeVisible()
  await expect(dialog).toContainText('receiver.invalid')
})
