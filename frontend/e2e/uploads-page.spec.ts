import { expect, test } from '@playwright/test'

const backend = 'http://127.0.0.1:18080'
const projectID = 'e2e'
const uiBase = `/ui/projects/${projectID}`

// W — an uploads list used to show its loading skeleton forever with no
// error banner when the storage backend was unreachable, because the
// underlying query could get stuck in TanStack Query's retry-pause state
// (parked waiting for the tab to regain focus/come online) without ever
// reaching status 'error'. The uploads list itself reads only database rows;
// an upload's file list reads the store. /e2e/storage/break flips the fake
// S3 backend this harness runs to return 500 for every request, reproducing
// a real backend outage end-to-end.
test('upload file list shows an explicit error instead of hanging when the backend is unreachable', async ({ page }) => {
  const name = `outage-${Date.now()}`
  const created = await page.request.post(`${backend}/api/projects/${projectID}/uploads`, {
    multipart: { name, files: { name: 'weights.bin', mimeType: 'application/octet-stream', buffer: Buffer.from('w') } },
  })
  expect(created.status()).toBe(201)

  const breakResp = await page.request.post(`${backend}/e2e/storage/break`)
  expect(breakResp.ok()).toBeTruthy()

  const panel = page.locator('.side-panel-panel')
  try {
    await page.goto(`${uiBase}/uploads`)
    await expect(page.getByRole('heading', { name: 'Models' })).toBeVisible()
    await page.getByText(name, { exact: true }).click()

    await expect(panel.getByText(/Failed to load files/)).toBeVisible()
    await expect(panel.getByRole('button', { name: 'Retry' })).toBeVisible()
  } finally {
    const fixResp = await page.request.post(`${backend}/e2e/storage/fix`)
    expect(fixResp.ok()).toBeTruthy()
  }

  // Retry against the now-healthy backend clears the error.
  await panel.getByRole('button', { name: 'Retry' }).click()
  await expect(panel.getByText(/Failed to load files/)).not.toBeVisible()
  await expect(panel.getByText('weights.bin')).toBeVisible()
})

test('Deploy on a model opens the deploy form with that model chosen', async ({ page }) => {
  // Digits only: the address must carry the name as text, not as a number.
  const name = `${Date.now()}`
  const created = await page.request.post(`${backend}/api/projects/${projectID}/uploads`, {
    multipart: { name, files: { name: 'weights.bin', mimeType: 'application/octet-stream', buffer: Buffer.from('w') } },
  })
  expect(created.status()).toBe(201)

  await page.goto(`${uiBase}/uploads`)
  await page.getByRole('button', { name: `Deploy ${name}`, exact: true }).click()
  await expect(page.getByRole('combobox', { name: 'Source', exact: true })).toContainText('Uploaded Model')
  await expect(page.getByRole('combobox', { name: 'Model', exact: true })).toContainText(name)
  await page.getByRole('tab', { name: 'YAML', exact: true }).click()
  await expect(page.locator('.cm-content')).toContainText(`from_upload: "${name}"`)
})
