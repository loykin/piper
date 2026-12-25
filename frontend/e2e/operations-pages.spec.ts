import { expect, test } from '@playwright/test'

const projectID = 'e2e'
const uiBase = `/ui/projects/${projectID}`
const backend = 'http://127.0.0.1:18080'

test('Agent Access executions tab exposes empty state and persisted policy', async ({ page }) => {
  await page.goto(`${uiBase}/agents`)
  await expect(page.getByRole('heading', { name: 'Agent Access' })).toBeVisible()
  await expect(page.getByText('No agent executions yet.')).toBeVisible()

  const policy = page.getByText('Execution Policy').locator('..').locator('[role="combobox"]')
  await policy.click()
  await page.getByRole('option', { name: 'Allowed' }).click()
  await expect(policy).toContainText('Allowed')
  await page.reload()
  await expect(page.getByText('Execution Policy').locator('..').locator('[role="combobox"]')).toContainText('Allowed')
})

test('creates an MLflow credential and manages an integration through the UI', async ({ page }) => {
  await page.goto(`${uiBase}/credentials/new`)
  await page.locator('#credential-name').fill('qa-mlflow-credential')
  await page.locator('#credential-kind').click()
  await page.getByRole('option', { name: 'MLflow' }).click()
  await page.getByPlaceholder('secret value').fill('qa-token')
  await page.getByRole('button', { name: 'Create Credential' }).click()
  await page.waitForURL(new RegExp(`${uiBase}/credentials$`))
  await expect(page.getByText('qa-mlflow-credential')).toBeVisible()

  await page.goto(`${uiBase}/integrations/mlflow`)
  await expect(page.getByRole('heading', { name: 'MLflow Integrations' })).toBeVisible()
  await expect(page.getByText('No MLflow integrations yet.')).toBeVisible()
  await page.getByRole('button', { name: 'New MLflow Integration' }).click()
  await page.locator('#mlflow-name').fill('qa-mlflow')
  await page.locator('#mlflow-uri').fill('https://mlflow.example.com')
  // No credential is a valid choice; the only one there is can be picked.
  await expect(page.locator('#mlflow-credential')).toContainText('None (server without login)')
  await page.locator('#mlflow-credential').click()
  await page.getByRole('option', { name: 'qa-mlflow-credential' }).click()
  await expect(page.locator('#mlflow-credential')).toContainText('qa-mlflow-credential')
  await page.getByRole('button', { name: 'Create MLflow Integration' }).click()
  await page.waitForURL(new RegExp(`${uiBase}/integrations/mlflow$`))

  const row = page.getByRole('row', { name: /qa-mlflow/ })
  await expect(row).toContainText('enabled')
  await row.click()
  // Export is off on the fixture server: the list and the detail panel both say so.
  await expect(page.getByRole('status').filter({ hasText: 'MLflow export is turned off on this server.' })).toHaveCount(2)
  await page.getByRole('button', { name: 'Edit' }).click()
  await expect(page.locator('#mlflow-name')).toHaveValue('qa-mlflow')
  await page.getByRole('button', { name: 'Cancel' }).click()

  await row.click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByRole('alertdialog')).toContainText('existing MLflow runs are not deleted.')
  const deleteResponse = page.waitForResponse(response => response.request().method() === 'DELETE' && response.url().includes('/mlflow-integrations/'))
  // A real click: this used to need dispatchEvent because the click that
  // reached the dialog also closed the side panel underneath it first.
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete Integration' }).click()
  expect((await deleteResponse).status()).toBe(204)
  const listResponse = await page.request.get(`${backend}/api/projects/${projectID}/mlflow-integrations?limit=20&offset=0`)
  expect(await listResponse.json()).toEqual([])
  await expect(row).toHaveCount(0)
  await expect(page.getByText('No MLflow integrations yet.')).toBeVisible()
})
