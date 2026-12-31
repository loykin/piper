import { expect, test } from '@playwright/test'
import { answerList } from './mock'

function member(id: string) {
  return {
    home_id: 'home-1', id, enabled: true, connection: 'connected', runtime: 'baremetal',
    connected_at: id === 'member-local' ? null : '2026-12-01T10:00:00Z', disconnected_at: null,
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
  }
}

function backends(storeURL: string, credentialRef: string) {
  return {
    artifact_store: {
      backend: 's3', url: storeURL, built_in: false, credential_ref: credentialRef, token_set: false,
      health: { state: 'healthy', message: '' },
    },
    stats: {
      metrics_backend: 'sqlite', time_range: true,
      metric_key_filter: true, pending_bytes: 0, health: { state: 'healthy', message: '' },
    },
  }
}

// The Backends page belongs to one Member: it defaults to the Local Member
// and, once another Member is chosen, reads that Member's backends and
// system credentials through the Home's Member-scoped system routes.
test('backends follow the selected Member', async ({ page }) => {
  await page.route(url => url.pathname === '/api/system/federation/members', route => answerList(route, [member('member-local'), member('member-remote')]))
  const remoteRequests: string[] = []
  await page.route('**/api/system/federation/members/member-remote/**', route => {
    const path = new URL(route.request().url()).pathname
    remoteRequests.push(path)
    if (path.endsWith('/backends')) {
      return route.fulfill({ json: backends('s3://remote-bucket?endpoint=http%3A%2F%2Fminio%3A9000&region=eu-west-1', 'remote-s3') })
    }
    if (path.endsWith('/credentials')) {
      return answerList(route, [{ name: 'remote-s3', kind: 's3', disabled: false, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z' }])
    }
    return route.fulfill({ status: 404, json: { error: 'not found' } })
  })

  const localBackends = page.waitForRequest(request => request.url().includes('/api/system/federation/members/member-local/backends'))
  await page.goto('/ui/backends')
  await localBackends
  const selector = page.locator('#backends-member')
  await expect(selector).toContainText('member-local (Bare metal, connected)')

  await selector.click()
  await page.getByRole('option', { name: 'member-remote (Bare metal, connected)' }).click()
  await expect(page).toHaveURL(/member=member-remote/)
  await expect(page.getByText('remote-s3', { exact: true }).first()).toBeVisible()
  await expect(page.getByText('in use', { exact: true })).toBeVisible()
  // The applied store is identifiable by its (redacted) URL.
  await expect(page.getByText('s3://remote-bucket?endpoint=http%3A%2F%2Fminio%3A9000&region=eu-west-1')).toBeVisible()
  expect(remoteRequests).toEqual(expect.arrayContaining([
    '/api/system/federation/members/member-remote/backends',
    '/api/system/federation/members/member-remote/credentials',
  ]))
})

// Each backend section shows its live health as a status badge, and a
// degraded statistics backend shows its (redacted) message.
test('backends show each section\'s health', async ({ page }) => {
  await page.route('**/api/system/federation/members/member-local/backends', route => {
    const body = backends('s3://bucket', '')
    body.stats.health = { state: 'degraded', message: 'statistics spool is full' }
    body.stats.pending_bytes = 2048
    return route.fulfill({ json: body })
  })
  await page.goto('/ui/backends?member=member-local')
  await expect(page.getByText('healthy', { exact: true })).toBeVisible()
  await expect(page.getByText('degraded', { exact: true })).toBeVisible()
  await expect(page.getByText('statistics spool is full')).toBeVisible()
  await expect(page.getByText(/^2(\.0)? KiB$/)).toBeVisible()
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
