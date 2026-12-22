import { expect, test } from '@playwright/test'

// The harness Member runs a fake S3 artifact store and the built-in
// statistics backends: each section shows its health as a status badge.
test('backends page shows each backend with its health', async ({ page }) => {
  await page.goto('/ui/backends')
  await expect(page.getByRole('heading', { name: 'Backends' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Artifact Store member-local' })).toBeVisible()
  await expect(page.getByText('S3-compatible', { exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Statistics member-local' })).toBeVisible()
  await expect(page.getByText('healthy', { exact: true })).toHaveCount(2)
})

// While the Member's backends load, the page holds one section in their
// place. It must not repeat the page title: one screen, one "Backends".
test('the page title is the only "Backends" heading while the backends load', async ({ page }) => {
  let release = () => {}
  const held = new Promise<void>(resolve => { release = resolve })
  await page.route('**/api/system/federation/members/member-local/backends', async route => {
    await held
    await route.continue()
  })
  await page.goto('/ui/backends')
  await expect(page.getByRole('heading', { name: 'Artifact Store and Statistics' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Backends' })).toHaveCount(1)
  release()
  await expect(page.getByRole('heading', { name: 'Artifact Store member-local' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Artifact Store and Statistics' })).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Backends' })).toHaveCount(1)
})

// V — the "Add S3-compatible Credential" form on the Backends page used to
// send no request at all and show no error when
// submitted with an empty Name, because the submit button was simply
// disabled with no explanation. This mirrors AlertRuleCreatePage's
// 'Name is required.' pattern: the button stays enabled once the
// kind-specific fields are filled, and an empty-name submit surfaces a
// visible error instead of doing nothing.
test('storage credential form shows an explicit error on empty-name submit, and succeeds once named', async ({ page }) => {
  await page.goto('/ui/backends')
  await expect(page.getByRole('heading', { name: 'Backends' })).toBeVisible()

  // The S3-only system credential editor is present but collapsed by
  // default; secret inputs are not rendered until the user opts in.
  await expect(page.getByRole('textbox', { name: 'access_key_id' })).not.toBeVisible()
  await expect(page.getByLabel('secret_access_key')).not.toBeVisible()
  await page.getByRole('button', { name: 'New Credential' }).click()
  await expect(page.getByRole('textbox', { name: 'access_key_id' })).toBeVisible()

  await page.getByRole('textbox', { name: 'access_key_id' }).fill('AKIAEXAMPLE')
  await page.getByLabel('secret_access_key').fill('supersecretvalue')

  const addButton = page.getByRole('button', { name: /Add S3-compatible Credential/ })
  await addButton.click()

  // No silent no-op: an explicit, visible validation error.
  await expect(page.getByText('Name is required.')).toBeVisible()

  // Filling the name clears the error and a real submit now succeeds —
  // confirms the fix only adds validation, it doesn't break the happy path.
  const credentialName = `e2e-cred-${Date.now()}`
  const nameInput = page.getByPlaceholder('s3-artifacts')
  await nameInput.fill(credentialName)
  await expect(page.getByText('Name is required.')).not.toBeVisible()
  await addButton.click()

  await expect(page.getByText(credentialName, { exact: true })).toBeVisible()

  // Clean up so this credential doesn't leak into other specs sharing the
  // same backend process. The credential name renders as a direct sibling
  // of its own "Delete" button inside one row div.
  const row = page.getByText(credentialName, { exact: true }).locator('..')
  await row.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('button', { name: 'Delete System Credential' }).click()
  await expect(page.getByText(credentialName, { exact: true })).not.toBeVisible()
})
