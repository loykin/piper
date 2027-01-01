import { expect, test } from '@playwright/test'
import { answerList } from './mock'

function member(id: string) {
  return {
    home_id: 'home-1', id, enabled: true, connection: 'connected', runtime: 'baremetal',
    connected_at: id === 'member-local' ? null : '2026-12-01T10:00:00Z', disconnected_at: null,
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
  }
}

// The harness Member runs a fake S3 store and keeps the rest in SQLite.
test('settings tell what a Member and the Home run with', async ({ page }) => {
  await page.goto('/ui/settings')
  await expect(page.getByRole('heading', { name: 'Settings', exact: true })).toBeVisible()
  for (const title of ['Artifact Store', 'Metrics', 'Database', 'Old Data']) {
    await expect(page.getByRole('heading', { name: title, exact: true })).toBeVisible()
  }
  await expect(page.getByText('healthy', { exact: true })).toHaveCount(4)
  await expect(page.getByText('Returned to the disk after each pass')).toBeVisible()

  await page.getByRole('tab', { name: 'Home' }).click()
  await expect(page).toHaveURL(/tab=home/)
  await expect(page.getByRole('heading', { name: 'Database', exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Artifact Store', exact: true })).toHaveCount(0)
})

// The page knows no section by name, so what a newer Member tells is shown.
// What it shows is the chosen Member's, and so are the credentials.
test('settings follow the selected Member, with sections the Home does not know', async ({ page }) => {
  await page.route(url => url.pathname === '/api/system/federation/members', route => answerList(route, [member('member-local'), member('member-remote')]))
  await page.route('**/api/system/federation/members/member-remote/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/settings')) {
      return route.fulfill({ json: { sections: [
        { title: 'Artifact Store', health: { state: 'degraded', message: 'the store answers slowly' }, items: [
          { key: 'storage.credentialRef', label: 'Credential', value: 'remote-s3', default: false },
          { key: 'storage.token', label: 'Token', value: 'Not set', default: true },
          { key: 'storage.kept', label: 'Deleted After', value: 'Never', default: true, always: true },
          { label: 'Bucket', value: 'remote-bucket', default: false },
        ] },
        { title: 'Quantum Queue', items: [{ key: 'quantum.depth', label: 'Depth', value: '7', default: false }] },
      ] } })
    }
    return answerList(route, [
      { name: 'remote-s3', kind: 's3', disabled: false, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
      { name: 'not-for-the-store', kind: 'generic', disabled: false, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' },
    ])
  })
  await page.goto('/ui/settings')
  const selector = page.locator('#settings-member')
  await expect(selector).toContainText('member-local (Bare metal, connected)')
  await selector.click()
  await page.getByRole('option', { name: 'member-remote (Bare metal, connected)' }).click()
  await expect(page).toHaveURL(/member=member-remote/)
  await expect(page.getByRole('heading', { name: 'Quantum Queue' })).toBeVisible()
  await expect(page.getByText('Depth', { exact: true })).toHaveAttribute('title', 'quantum.depth')
  await expect(page.getByText('degraded', { exact: true })).toBeVisible()
  await expect(page.getByText('the store answers slowly')).toBeVisible()
  // What nobody set is left out, except what is worth seeing.
  await expect(page.getByText('Deleted After', { exact: true })).toBeVisible()
  await expect(page.getByText('Token', { exact: true })).toHaveCount(0)
  await page.getByRole('switch', { name: 'Show Defaults' }).click()
  await expect(page.getByText('Token', { exact: true })).toBeVisible()
  await expect(page.getByText('default', { exact: true })).toHaveCount(2)
  await expect(page.getByText('in use', { exact: true })).toBeVisible()
  await expect(page.getByText('not-for-the-store')).toHaveCount(0)
})

test('an older Member says that it cannot tell its settings', async ({ page }) => {
  await page.route('**/api/system/federation/members/member-local/settings', route => route.fulfill({ status: 404, json: { error: 'not found' } }))
  await page.goto('/ui/settings')
  await expect(page.getByText('This Member runs an older version of Piper')).toBeVisible()
})

// The button stays enabled and a wrong form says what is missing.
test('storage credential form shows an explicit error on empty-name submit, and succeeds once named', async ({ page }) => {
  await page.goto('/ui/settings')
  // The form is collapsed, and its secret inputs are not rendered, until it is opened.
  await expect(page.getByRole('button', { name: 'New Credential' })).toBeVisible()
  await expect(page.getByLabel('secret_access_key')).not.toBeVisible()
  await page.getByRole('button', { name: 'New Credential' }).click()
  await page.getByRole('textbox', { name: 'access_key_id' }).fill('AKIAEXAMPLE')
  await page.getByLabel('secret_access_key').fill('supersecretvalue')

  const addButton = page.getByRole('button', { name: 'Add S3 Credential' })
  await addButton.click()
  await expect(page.getByText('Name is required.')).toBeVisible()

  const credentialName = `e2e-cred-${Date.now()}`
  await page.getByPlaceholder('s3-artifacts').fill(credentialName)
  await expect(page.getByText('Name is required.')).not.toBeVisible()
  await addButton.click()
  await expect(page.getByText(credentialName, { exact: true })).toBeVisible()

  // Other specs share this server.
  const row = page.getByText(credentialName, { exact: true }).locator('..')
  await row.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('button', { name: 'Delete System Credential' }).click()
  await expect(page.getByText(credentialName, { exact: true })).not.toBeVisible()
})
