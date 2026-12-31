import { expect, test } from '@playwright/test'
import { answerList } from './mock'

const api = '/api/projects/e2e'
const ui = '/ui/projects/e2e'

// A ModelService serves either a pipeline artifact or an upload of the
// project (docs/design/project-isolation.md §2.1). Choosing Uploaded Model in the
// form must emit only from_upload with the picked name.
test('deploy form emits from_upload for an upload source', async ({ page }) => {
  await page.route(url => url.pathname === `${api}/uploads`, route => answerList(route, [{
    project_id: 'e2e', id: 'u1', name: 'resnet50', file_count: 2, size_bytes: 12,
    created_by: '', created_at: '2026-12-05T00:00:00Z',
  }]))
  await page.goto(`${ui}/serving`)
  await page.getByRole('button', { name: 'Deploy Service', exact: true }).click()

  await page.getByRole('combobox', { name: 'Source', exact: true }).click()
  await page.getByRole('option', { name: 'Uploaded Model', exact: true }).click()
  await page.getByRole('combobox', { name: 'Model', exact: true }).click()
  await page.getByRole('option', { name: 'resnet50', exact: true }).click()
  await page.getByRole('textbox', { name: 'Service Name', exact: true }).fill('upload-service')

  await page.getByRole('tab', { name: 'YAML', exact: true }).click()
  const manifest = page.locator('.cm-content')
  await expect(manifest).toContainText('from_upload: "resnet50"')
  await expect(manifest).not.toContainText('from_artifact')
})

// The server refuses a name in use; the person confirms its message and the
// same request goes again with replace.
test('deploying over an existing service asks before replacing it', async ({ page }) => {
  await page.route(url => url.pathname === `${api}/uploads`, route => answerList(route, [{
    project_id: 'e2e', id: 'u1', name: 'resnet50', file_count: 2, size_bytes: 12,
    created_by: '', created_at: '2026-12-05T00:00:00Z',
  }]))
  const live = {
    project_id: 'e2e', name: 'live-model', status: 'running', endpoint: 'http://127.0.0.1:9911', artifact: 'upload:resnet50',
    created_at: '2026-12-05T00:00:00Z', updated_at: '2026-12-05T00:00:00Z',
  }
  const message = 'service "live-model" already exists (running, http://127.0.0.1:9911); replacing it stops it'
  const sent: string[] = []
  await page.route(new RegExp(`${api}/services(\\?.*)?$`), route => {
    if (route.request().method() === 'POST') {
      const { search } = new URL(route.request().url())
      sent.push(search)
      return search ? route.fulfill({ status: 201, json: live }) : route.fulfill({ status: 409, json: { error: message, code: 'service_exists' } })
    }
    return route.fulfill({ json: [live], headers: { 'X-Total-Count': '1' } })
  })

  await page.goto(`${ui}/serving`)
  // Its endpoint is an address beside the runtime; the browser opens it through the server.
  await expect(page.getByRole('link', { name: 'Open', exact: true })).toHaveAttribute('href', '/projects/e2e/services/predict/live-model/')
  await page.getByRole('button', { name: 'Deploy Service', exact: true }).click()
  await page.getByRole('combobox', { name: 'Source', exact: true }).click()
  await page.getByRole('option', { name: 'Uploaded Model', exact: true }).click()
  await page.getByRole('combobox', { name: 'Model', exact: true }).click()
  await page.getByRole('option', { name: 'resnet50', exact: true }).click()

  await page.getByRole('textbox', { name: 'Service Name', exact: true }).fill('live-model')

  const submit = page.locator('form').getByRole('button', { name: 'Deploy Service', exact: true })
  await submit.click()
  const dialog = page.getByRole('alertdialog')
  await expect(dialog).toContainText('Replace this service?')
  await expect(dialog).toContainText(message)
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  expect(sent).toEqual([''])

  await submit.click()
  await dialog.getByRole('button', { name: 'Replace Service', exact: true }).click()
  await expect.poll(() => sent).toEqual(['', '', '?replace=true'])
})
