import { expect, test } from '@playwright/test'

const uiBase = '/ui/projects/e2e'

function member(id: string) {
  return {
    home_id: 'home-1', id, enabled: true, connection: 'connected',
    connected_at: id === 'member-local' ? null : '2026-12-01T10:00:00Z', disconnected_at: null,
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
  }
}

// The Storage page's Configuration tab belongs to one Member: it defaults
// to the Local Member and, once another Member is chosen, reads that
// Member's storage settings and system credentials through the Home's
// Member-scoped system routes.
test('storage configuration follows the selected Member', async ({ page }) => {
  await page.route('**/api/system/federation/members', route => route.fulfill({ json: [member('member-local'), member('member-remote')] }))
  const remoteRequests: string[] = []
  await page.route('**/api/system/federation/members/member-remote/**', route => {
    const path = new URL(route.request().url()).pathname
    remoteRequests.push(path)
    if (path.endsWith('/storage/settings')) {
      const url = 's3://remote-bucket?endpoint=http%3A%2F%2Fminio%3A9000&region=eu-west-1'
      return route.fulfill({ json: { config: { url, token_set: false, credentialRef: 'remote-s3' }, effective: { backend: 's3', url } } })
    }
    if (path.endsWith('/credentials')) {
      return route.fulfill({ json: [{ name: 'remote-s3', kind: 's3', disabled: false, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' }] })
    }
    return route.fulfill({ status: 404, json: { error: 'not found' } })
  })

  const localSettings = page.waitForRequest(request => request.url().includes('/api/system/federation/members/member-local/storage/settings'))
  await page.goto(`${uiBase}/storage?tab=config`)
  await localSettings
  const selector = page.locator('#storage-member')
  await expect(selector).toContainText('member-local (connected)')

  await selector.click()
  await page.getByRole('option', { name: 'member-remote (connected)' }).click()
  await expect(page).toHaveURL(/member=member-remote/)
  await expect(page.getByText('remote-s3', { exact: true })).toBeVisible()
  await expect(page.getByText('in use', { exact: true })).toBeVisible()
  // The applied store is identifiable, not just its backend type.
  await expect(page.getByText('Bucket: remote-bucket')).toBeVisible()
  await expect(page.getByText('Endpoint: http://minio:9000')).toBeVisible()
  await expect(page.getByText('Region: eu-west-1')).toBeVisible()
  expect(remoteRequests).toEqual(expect.arrayContaining([
    '/api/system/federation/members/member-remote/storage/settings',
    '/api/system/federation/members/member-remote/credentials',
  ]))
})

// A Home without a Local Member starts with an empty directory: the root
// asks to create a project, its button opens the create form, and the
// project switcher says there is none.
test('an empty project directory asks to create a project', async ({ page }) => {
  await page.route('**/api/projects', route => {
    if (route.request().method() === 'GET') return route.fulfill({ json: [] })
    return route.fallback()
  })
  await page.goto('/ui/')
  await expect(page.getByRole('heading', { name: 'No Projects Yet' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Create Project' })).toHaveAttribute('href', /\/projects\/new$/)
  await expect(page.getByText('No projects yet').first()).toBeVisible()

  // The button opens the create form; `new` is not read as a project id.
  await page.getByRole('link', { name: 'Create Project' }).click()
  await expect(page).toHaveURL(/\/ui\/projects\/new$/)
  await expect(page.getByLabel('Project ID')).toBeVisible()
  await expect(page).toHaveURL(/\/ui\/projects\/new$/)
})
