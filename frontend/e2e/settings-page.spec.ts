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
  for (const title of ['Artifact Store', 'Metrics', 'Database']) {
    await expect(page.getByRole('heading', { name: title, exact: true })).toBeVisible()
  }
  await expect(page.getByText('healthy', { exact: true })).toHaveCount(3)

  await page.getByRole('tab', { name: 'Home' }).click()
  await expect(page).toHaveURL(/tab=home/)
  await expect(page.getByRole('heading', { name: 'Database', exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Artifact Store', exact: true })).toHaveCount(0)
})

// The page knows no section by name, so what a newer Member tells is shown.
// What it shows is the chosen Member's.
test('settings follow the selected Member, with sections the Home does not know', async ({ page }) => {
  await page.route(url => url.pathname === '/api/system/federation/members', route => answerList(route, [member('member-local'), member('member-remote')]))
  await page.route('**/api/system/federation/members/member-remote/settings', route => route.fulfill({ json: { sections: [
    { title: 'Artifact Store', health: { state: 'degraded', message: 'the store answers slowly' }, items: [{ label: 'Bucket', value: 'remote-bucket' }] },
    { title: 'Quantum Queue', items: [{ label: 'Depth', value: '7', help: 'How many wait.' }] },
  ] } }))
  await page.goto('/ui/settings')
  const selector = page.locator('#settings-member')
  await expect(selector).toContainText('member-local (Bare metal, connected)')
  await selector.click()
  await page.getByRole('option', { name: 'member-remote (Bare metal, connected)' }).click()
  await expect(page).toHaveURL(/member=member-remote/)
  await expect(page.getByRole('heading', { name: 'Quantum Queue' })).toBeVisible()
  await expect(page.getByText('Depth', { exact: true })).toBeVisible()
  await expect(page.getByText('How many wait.')).toBeVisible()
  await expect(page.getByText('remote-bucket')).toBeVisible()
  await expect(page.getByText('degraded', { exact: true })).toBeVisible()
  await expect(page.getByText('the store answers slowly')).toBeVisible()
})

