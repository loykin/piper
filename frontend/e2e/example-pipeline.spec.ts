import { expect, test, type Page } from '@playwright/test'

// The way a new user takes through the example (docs/design/example-pipeline.md):
// template → run → Deploy on the model → a filled-in deploy form. Serving it
// is the golden e2e's part.

async function createProject(page: Page, id: string, withExample: boolean) {
  await page.goto('/ui/projects/new')
  await page.locator('#project-id').fill(id)
  await page.locator('#project-name').fill(id)
  const checkbox = page.getByRole('checkbox', { name: 'Add an Example Pipeline' })
  await expect(checkbox).toBeChecked()
  if (!withExample) await checkbox.click()
  await page.getByRole('button', { name: 'Create Project', exact: true }).click()
}

test('a new project starts with the example, which leads to a filled-in deploy form', async ({ page }) => {
  const id = `example-${Date.now()}`
  await createProject(page, id, true)
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${id}/pipelines$`))
  await expect(page.getByRole('button', { name: 'Add Example', exact: true })).toHaveCount(0)
  const template = page.getByRole('row', { name: /example-house-price.*1 version/ })
  await template.getByRole('button', { name: 'Expand group' }).click()
  const version = page.getByRole('row', { name: /v1/ })
  expect((await template.boundingBox())!.height).toBe((await version.boundingBox())!.height)
  await version.getByRole('button', { name: 'Run' }).click()
  await page.getByRole('button', { name: 'Start Run', exact: true }).click()
  await page.waitForURL(new RegExp(`/ui/projects/${id}/runs/[^/]+$`))
  const run = page.url().split('/').pop()!

  await page.getByRole('button', { name: 'Deploy train/model', exact: true }).click({ timeout: 60_000 })
  await expect(page.getByRole('heading', { name: 'Deploy Service', exact: true })).toBeVisible()
  await expect(page.getByRole('combobox', { name: 'Pipeline', exact: true })).toContainText('example-house-price')
  await page.getByRole('textbox', { name: 'Service Name', exact: true }).fill('house-price')
  await page.getByRole('tab', { name: 'YAML', exact: true }).click()
  const manifest = page.locator('.cm-content')
  for (const line of ['pipeline: "example-house-price"', `run: "${run}"`, 'step: "train"', 'artifact: "model"', '$PIPER_MODEL_DIR/serve.py']) {
    await expect(manifest).toContainText(line)
  }
})

test('a project without the example can add it from its Templates page, also beside other templates', async ({ page, request }) => {
  const id = `plain-${Date.now()}`
  await createProject(page, id, false)
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${id}/pipelines$`))
  const yaml = 'apiVersion: piper/v1\nkind: Pipeline\nmetadata:\n  name: own\nspec:\n  steps:\n    - name: a\n      run:\n        command: [echo, hi]\n'
  expect((await request.post(`/api/projects/${id}/pipeline-templates`, { data: { yaml } })).ok()).toBe(true)
  await page.goto(`/ui/projects/${id}/pipelines`)
  await expect(page.getByRole('row', { name: /own.*1 version/ })).toBeVisible()
  await page.getByRole('button', { name: 'Add Example', exact: true }).click()
  await expect(page.getByRole('row', { name: /example-house-price.*1 version/ })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Add Example', exact: true })).toHaveCount(0)
})
