import { expect, test } from '@playwright/test'

const api = '/api/projects/e2e'
const ui = '/ui/projects/e2e'

// A ModelService serves either a pipeline artifact or an upload of the
// project (docs/design/project-isolation.md §2.1). Choosing Upload in the
// form must emit only from_upload with the picked name.
test('deploy form emits from_upload for an upload source', async ({ page }) => {
  await page.route(`**${api}/uploads`, route => route.fulfill({ json: [{
    project_id: 'e2e', id: 'u1', name: 'resnet50', file_count: 2, size_bytes: 12,
    created_by: '', created_at: '2026-12-05T00:00:00Z',
  }] }))
  await page.goto(`${ui}/serving`)
  await page.getByRole('button', { name: 'Deploy Service', exact: true }).click()

  await page.getByRole('combobox', { name: 'Source', exact: true }).click()
  await page.getByRole('option', { name: 'Upload', exact: true }).click()
  await page.getByRole('combobox', { name: 'Upload', exact: true }).click()
  await page.getByRole('option', { name: 'resnet50', exact: true }).click()
  await page.getByRole('textbox', { name: 'Service Name', exact: true }).fill('upload-service')

  await page.getByRole('tab', { name: 'YAML', exact: true }).click()
  const manifest = page.locator('.cm-content')
  await expect(manifest).toContainText('from_upload: "resnet50"')
  await expect(manifest).not.toContainText('from_artifact')
})
