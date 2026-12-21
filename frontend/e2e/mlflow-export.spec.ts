import { expect, test } from '@playwright/test'

const uiBase = '/ui/projects/e2e'
const notice = 'MLflow export is turned off on this server.'

// The fixture server runs with integrations.mlflow.enabled off (the
// default): the integrations list and the create form say so, with the
// config key to set, so a saved integration does not look like it exports.
for (const path of ['integrations/mlflow', 'integrations/mlflow/new']) {
  test(`${path} says MLflow export is off on this server`, async ({ page }) => {
    await page.goto(`${uiBase}/${path}`)
    const status = page.getByRole('status').filter({ hasText: notice })
    await expect(status).toBeVisible()
    await expect(status).toContainText('integrations.mlflow.enabled: true')
  })
}

test('no export notice when the server exports to MLflow', async ({ page }) => {
  await page.route('**/api/projects/e2e/system-settings', async route => {
    const response = await route.fetch()
    const settings = await response.json()
    return route.fulfill({ response, json: { ...settings, integrations: { mlflow: { enabled: true } } } })
  })
  const settingsRead = page.waitForResponse(response => response.url().endsWith('/system-settings'))
  await page.goto(`${uiBase}/integrations/mlflow/new`)
  await settingsRead
  await expect(page.getByRole('heading', { name: 'New MLflow Integration', exact: true })).toBeVisible()
  await expect(page.getByText(notice)).toHaveCount(0)
})
