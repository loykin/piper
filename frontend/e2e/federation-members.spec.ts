import { expect, test, type Page } from '@playwright/test'

const uiBase = '/ui/projects/e2e'
const DISCONNECTED_AT = '2026-12-01T11:00:00Z'

type Connection = 'connected' | 'disconnected' | 'never_connected'

function member(id: string, connection: Connection, runtime = 'baremetal') {
  return {
    home_id: 'home-1', id, enabled: true, connection, runtime: connection === 'never_connected' ? '' : runtime,
    connected_at: connection === 'never_connected' || id === 'member-local' ? null : '2026-12-01T10:00:00Z',
    disconnected_at: connection === 'disconnected' ? DISCONNECTED_AT : null,
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
  }
}

// The Home's members API (the fixture server runs no federation
// directory): the list, and the paged list the Federation Members page
// reads.
async function routeMembers(page: Page, members: ReturnType<typeof member>[]) {
  await page.route(url => url.pathname === '/api/system/federation/members', route => {
    const url = new URL(route.request().url())
    if (!url.searchParams.has('limit')) return route.fulfill({ json: members })
    const limit = Number(url.searchParams.get('limit'))
    const offset = Number(url.searchParams.get('offset') ?? 0)
    return route.fulfill({ json: members.slice(offset, offset + limit), headers: { 'X-Total-Count': String(members.length) } })
  })
}

// The Federation Members page shows each Member's runtime and its
// connection state as a badge, and is in the sidebar of a Home that serves the directory.
test('federation members page shows each runtime and connection state', async ({ page }) => {
  await page.route('**/api/capabilities', async route => {
    const response = await route.fetch()
    return route.fulfill({ response, json: { ...(await response.json()), federation: true } })
  })
  await routeMembers(page, [member('member-local', 'connected'), member('member-a', 'disconnected', 'k8s'), member('member-b', 'never_connected')])

  await page.goto(`${uiBase}/schedules`)
  await page.getByRole('button', { name: 'Federation Members' }).click()
  await expect(page).toHaveURL(/\/ui\/federation\/members$/)
  await expect(page.getByRole('heading', { name: 'Federation Members' })).toBeVisible()
  const disconnectedSince = await page.evaluate(at => new Date(at).toLocaleString(), DISCONNECTED_AT)
  const rowOf = (id: string) => page.getByRole('row').filter({ hasText: id })
  await expect(rowOf('member-local')).toContainText(/Bare metal.*connected/)
  await expect(rowOf('member-a')).toContainText(`disconnected since ${disconnectedSince}`)
  await expect(rowOf('member-a')).toContainText('Kubernetes')
  await expect(rowOf('member-b')).toContainText(/—.*never connected/)

  await rowOf('member-a').click()
  await expect(page.locator('dt', { hasText: /^Runtime$/ }).locator('xpath=following-sibling::dd[1]')).toHaveText('Kubernetes')
  await rowOf('member-b').click()
  await expect(page.getByText('Remote Member', { exact: true })).toBeVisible()
  await expect(page.getByText(/shows never connected until it enrolls again/)).toBeVisible()
})

// A Member that is not connected is listed but cannot be picked; a page
// asked for it shows why and does not call it.
test('member select disables Members that are not connected', async ({ page }) => {
  await routeMembers(page, [member('member-local', 'connected'), member('member-remote', 'never_connected')])
  const remoteRequests: string[] = []
  await page.route('**/api/system/federation/members/member-remote/**', route => {
    remoteRequests.push(new URL(route.request().url()).pathname)
    return route.fulfill({ status: 503, json: { error: 'member unavailable' } })
  })

  await page.goto('/ui/backends')
  const selector = page.locator('#backends-member')
  await expect(selector).toContainText('member-local (Bare metal, connected)')
  await selector.click()
  const remote = page.getByRole('option', { name: 'member-remote (never connected)' })
  await expect(remote).toHaveAttribute('aria-disabled', 'true')
  await page.keyboard.press('Escape')

  await page.goto('/ui/backends?member=member-remote')
  await expect(page.getByText('member-remote is never connected; pick a connected Member.')).toBeVisible()
  await expect(page.getByRole('heading', { name: /^Artifact Store/ })).toHaveCount(0)
  expect(remoteRequests).toEqual([])
})

// With no Member connected, a project cannot be created: the form says why.
test('project create is blocked when no Member is connected', async ({ page }) => {
  await routeMembers(page, [member('member-a', 'disconnected'), member('member-b', 'never_connected')])
  await page.goto('/ui/projects/new')
  await expect(page.getByText('No Member is connected. Start a Member with the token from "piper member token".')).toBeVisible()
  await expect(page.locator('#project-owner-member')).toBeDisabled()
  await expect(page.getByRole('button', { name: 'Create Project' })).toBeDisabled()
})

// A project keeps its owner, so between several Members the person chooses,
// and the runtime of each is there to choose by.
test('project create leaves the choice between several Members open', async ({ page }) => {
  await routeMembers(page, [member('member-a', 'connected'), member('member-b', 'connected', 'k8s')])
  await page.goto('/ui/projects/new')
  const owner = page.locator('#project-owner-member')
  await expect(owner).toContainText('Select a Member')
  await page.getByLabel('Project ID').fill('p1')
  await page.getByLabel('Name', { exact: true }).fill('P1')
  await page.getByRole('button', { name: 'Create Project' }).click()
  await expect(page.getByText('Owner Member is required.')).toBeVisible()
  await owner.click()
  await expect(page.getByRole('option', { name: 'member-a (Bare metal, connected)' })).toBeVisible()
  await page.getByRole('option', { name: 'member-b (Kubernetes, connected)' }).click()
  await expect(owner).toContainText('member-b')
})
