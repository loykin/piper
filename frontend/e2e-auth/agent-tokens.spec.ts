import { expect, test, type Page } from '@playwright/test'
import { addMemberViaAPI, admin, createUserViaAPI, signIn, signOut, type Account } from './helpers'

// Agent tokens on Agent Access → Connect (docs/design/mcp-access-tokens.md): the
// secret is shown once with the client setup, only its prefix afterwards;
// a token's role is at most its holder's; a non-admin sees only their own
// tokens, a project admin everyone's.

const SECRET = /piper_agent_[0-9a-f]{64}/

async function createToken(page: Page, project: string, name: string): Promise<string> {
  await page.goto(`/ui/projects/${project}/agents?tab=connect`)
  await page.getByRole('button', { name: 'New Token', exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${project}/agents/tokens/new$`))
  await page.locator('#token-name').fill(name)
  await page.getByRole('button', { name: 'Create Token', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Token Created' })).toBeVisible()
  const secret = SECRET.exec(await page.getByRole('main').innerText())?.[0]
  expect(secret).toBeTruthy()
  return secret!
}

test('Connect offers a token as soon as you add yourself to the project', async ({ page }) => {
  const project = `join-${Date.now()}`
  await signIn(page, admin)
  const created = await page.request.post('/api/projects', { data: { id: project, name: project } })
  expect(created.ok(), await created.text()).toBeTruthy()

  await page.goto(`/ui/projects/${project}/agents?tab=connect`)
  await expect(page.getByText('Add yourself to the project to create a token')).toBeVisible()

  // By the menu, as a user goes: a page load would hide a stale list.
  const sidebar = page.locator('[data-sidebar="content"]')
  await sidebar.getByRole('button', { name: 'Members', exact: true }).click()
  await page.getByRole('button', { name: 'Add Member', exact: true }).click()
  await page.locator('#member-username').click()
  await page.getByRole('option', { name: admin.username, exact: true }).click()
  await page.getByRole('button', { name: 'Add Member', exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${project}/members$`))
  await sidebar.getByRole('button', { name: 'Agent Access', exact: true }).click()
  await page.getByRole('button', { name: 'Connect', exact: true }).click()
  await expect(page.getByRole('button', { name: 'New Token', exact: true })).toBeVisible()
  await signOut(page, admin)
})

test('a token is shown once, listed by prefix, revoked, and limited by role and holder', async ({ page }) => {
  const suffix = Date.now()
  const project = `agents-${suffix}`
  const viewer: Account = { username: `tok-viewer-${suffix}`, password: 'viewer-password-1' }
  const member: Account = { username: `tok-member-${suffix}`, password: 'member-password-1' }
  const other: Account = { username: `tok-other-${suffix}`, password: 'other-password-1' }

  await signIn(page, admin)
  const created = await page.request.post('/api/projects', { data: { id: project, name: `Agents ${suffix}` } })
  expect(created.ok(), await created.text()).toBeTruthy()
  for (const account of [viewer, member, other]) await createUserViaAPI(page, account)
  await addMemberViaAPI(page, project, viewer.username, 'viewer')
  await addMemberViaAPI(page, project, member.username, 'member')
  await addMemberViaAPI(page, project, other.username, 'member')
  await signOut(page, admin)

  // Member: create → the secret once, filled into every client setup.
  await signIn(page, member)
  const secret = await createToken(page, project, 'laptop')
  const main = page.getByRole('main')
  const endpoint = new URL(`/api/projects/${project}/mcp`, page.url()).toString()
  await expect(main.getByText(`claude mcp add --transport http piper-${project} ${endpoint} --header "Authorization: Bearer ${secret}"`, { exact: true })).toBeVisible()
  // .mcp.json is meant to be committed: it reads the token from PIPER_TOKEN,
  // and only the export command carries the secret.
  await main.getByRole('tab', { name: '.mcp.json' }).click()
  await expect(main.locator('pre').last()).toContainText('"Authorization": "Bearer ${PIPER_TOKEN}"')
  await expect(main.locator('pre').last()).not.toContainText(secret)
  await expect(main.getByText(`export PIPER_TOKEN=${secret}`, { exact: true })).toBeVisible()
  await main.getByRole('tab', { name: 'Claude Desktop' }).click()
  await expect(main.locator('pre').last()).toContainText(`"AUTH_HEADER": "Bearer ${secret}"`)

  // Leave and come back: the secret is gone everywhere; the list shows its prefix.
  await page.getByRole('button', { name: 'Done', exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${project}/agents\\?tab=connect$`))
  const prefix = `piper_agent_${secret.slice('piper_agent_'.length, 'piper_agent_'.length + 8)}…`
  await expect(main.getByText(prefix, { exact: true })).toBeVisible()
  await page.goBack()
  await expect(page.getByRole('heading', { name: 'New Token' })).toBeVisible()
  await page.goto(`/ui/projects/${project}/agents?tab=connect`)
  await expect(main.getByText('laptop', { exact: true })).toBeVisible()
  expect(await page.content()).not.toContain(secret)
  const stored = await page.evaluate(() => JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage }))
  expect(stored).not.toContain(secret)

  // A second token stays for the visibility checks below; revoke the first.
  await createToken(page, project, 'ci')
  await page.goto(`/ui/projects/${project}/agents?tab=connect`)
  await main.getByText('laptop', { exact: true }).click()
  await page.locator('.side-panel-panel').getByRole('button', { name: 'Revoke laptop' }).click()
  await page.getByRole('button', { name: 'Revoke Agent Token', exact: true }).click()
  await expect(main.getByText('laptop', { exact: true })).toHaveCount(0)
  await expect(main.getByText('ci', { exact: true })).toBeVisible()
  await signOut(page, member)

  // Viewer: only the viewer role is offered, and a viewer token works.
  await signIn(page, viewer)
  await page.goto(`/ui/projects/${project}/agents/tokens/new`)
  await page.locator('#token-role').click()
  await expect(page.getByRole('option')).toHaveText(['Viewer'])
  await page.keyboard.press('Escape')
  await page.locator('#token-name').fill('viewer-agent')
  await page.getByRole('button', { name: 'Create Token', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Token Created' })).toBeVisible()
  await page.getByRole('button', { name: 'Done', exact: true }).click()
  await expect(main.getByText('viewer-agent', { exact: true })).toBeVisible()
  await expect(main.getByText('ci', { exact: true })).toHaveCount(0)
  await signOut(page, viewer)

  // Another member sees neither the member's nor the viewer's token.
  await signIn(page, other)
  await page.goto(`/ui/projects/${project}/agents?tab=connect`)
  await expect(main.getByText('No agent tokens yet.')).toBeVisible()
  await expect(main.getByText('ci', { exact: true })).toHaveCount(0)
  await signOut(page, other)

  // The project admin (a system admin) sees every holder's token and revokes one.
  // Not a member, they cannot create a token and are told why.
  await signIn(page, admin)
  await page.goto(`/ui/projects/${project}/agents?tab=connect`)
  await expect(main.getByText(/Add yourself to the project to create a token/)).toBeVisible()
  await expect(main.getByRole('button', { name: 'New Token', exact: true })).toHaveCount(0)
  await page.goto(`/ui/projects/${project}/agents/tokens/new`)
  await expect(main.getByText(/Add yourself to the project to create a token/)).toBeVisible()
  await expect(page.locator('#token-name')).toHaveCount(0)
  await page.goto(`/ui/projects/${project}/agents?tab=connect`)
  await expect(main.getByRole('columnheader', { name: 'Holder' })).toBeVisible()
  await expect(main.getByText(member.username, { exact: true })).toBeVisible()
  await expect(main.getByText('viewer-agent', { exact: true })).toBeVisible()
  await main.getByText('ci', { exact: true }).click()
  await page.locator('.side-panel-panel').getByRole('button', { name: 'Revoke ci' }).click()
  await page.getByRole('button', { name: 'Revoke Agent Token', exact: true }).click()
  await expect(main.getByText('ci', { exact: true })).toHaveCount(0)

  // The way in is the one the hint names: they are a candidate like anyone
  // else, and as a member they hold a token, are listed and can be removed.
  await page.goto(`/ui/projects/${project}/members/new`)
  const username = page.locator('#member-username')
  await username.click()
  await page.getByRole('option', { name: admin.username, exact: true }).click()
  await page.getByRole('button', { name: 'Add Member', exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/ui/projects/${project}/members$`))
  await expect(main.getByText(admin.username, { exact: true })).toBeVisible()
  await createToken(page, project, 'admin-agent')
  const membersPath = `/api/projects/${project}/members`
  const listed = await (await page.request.get(membersPath)).json() as { user_id: string; username: string }[]
  const self = listed.find(m => m.username === admin.username)!
  expect((await page.request.delete(`${membersPath}/${self.user_id}`)).ok()).toBeTruthy()
  await page.goto(`/ui/projects/${project}/agents?tab=connect`)
  await expect(main.getByText(/Add yourself to the project to create a token/)).toBeVisible()
})

// With every account already a member the form says where accounts come from.
test('a project whose accounts are all members points to System > Users', async ({ page }) => {
  await signIn(page, admin)
  const project = `full-${Date.now()}`
  expect((await page.request.post('/api/projects', { data: { id: project, name: project } })).ok()).toBeTruthy()
  await page.route(`**/api/projects/${project}/members/candidates`, route => route.fulfill({ json: [] }))
  await page.goto(`/ui/projects/${project}/members/new`)
  await page.getByRole('main').getByRole('link', { name: 'System > Users' }).click()
  await expect(page).toHaveURL(/\/ui\/users$/)
})
