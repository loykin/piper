import { expect, test, type Page } from '@playwright/test'
import { admin, signIn, signOut, type Account } from './helpers'

// How people get an account, a password and out again (docs/design/user-accounts.md).

const panel = (page: Page) => page.locator('.side-panel-panel')

async function openUser(page: Page, username: string) {
  await page.goto('/ui/users')
  await page.getByLabel('Data grid').getByText(username, { exact: true }).click()
  await expect(panel(page).getByText(username).first()).toBeVisible()
}

async function tryToSignIn(page: Page, account: Account) {
  await page.locator('#username').fill(account.username)
  await page.locator('#password').fill(account.password)
  await page.getByRole('button', { name: 'Sign In', exact: true }).click()
}

async function signUp(page: Page, account: Account) {
  await page.goto('/ui/login')
  await page.getByRole('button', { name: 'Create an Account', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Sign up for piper' })).toBeVisible()
  await page.locator('#username').fill(account.username)
  await page.locator('#password').fill('short')
  await page.getByRole('button', { name: 'Sign Up', exact: true }).click()
  await expect(page.getByText('Password must be at least 8 characters.')).toBeVisible()
  await page.locator('#password').fill(account.password)
  await page.getByRole('button', { name: 'Sign Up', exact: true }).click()
  await expect(page.getByRole('status')).toContainText(`${account.username} is waiting for an admin's approval`)
}

test('a person signs up, waits, and an admin approves them into a project or rejects them', async ({ page }) => {
  const suffix = Date.now()
  const dana: Account = { username: `dana-${suffix}`, password: 'dana-password-1' }
  const eve: Account = { username: `eve-${suffix}`, password: 'eve-password-12' }
  await signIn(page, admin)
  await signOut(page, admin)

  await signUp(page, dana)
  await tryToSignIn(page, dana)
  await expect(page.getByRole('alert')).toContainText("waiting for an admin's approval")
  await expect(page).toHaveURL(/\/login/)
  await signUp(page, eve)

  await signIn(page, admin)
  await expect(page.getByLabel('2 awaiting approval')).toBeVisible()
  await openUser(page, dana.username)
  await panel(page).locator('#approve-project').click()
  await page.getByRole('option', { name: 'default', exact: false }).first().click()
  await expect(panel(page).locator('#approve-role')).toContainText('Viewer')
  await panel(page).getByRole('button', { name: 'Approve', exact: true }).click()
  await expect(panel(page).getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0)
  await expect(panel(page).getByText('viewer', { exact: true })).toBeVisible()
  await expect(page.getByLabel('1 awaiting approval')).toBeVisible()

  await openUser(page, eve.username)
  await panel(page).getByRole('button', { name: 'Reject', exact: true }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete User', exact: true }).click()
  await expect(page.getByText(eve.username, { exact: true })).toHaveCount(0)
  await expect(page.getByLabel(/awaiting approval/)).toHaveCount(0)
  await signOut(page, admin)

  // Their own password, so nothing to change; they land in the project.
  await signIn(page, dana)
  await expect(page).toHaveURL(/\/ui\/projects\/default\/pipelines$/)
})

test('a temporary password is changed at the first sign-in, and later from the account menu', async ({ page }) => {
  const user: Account = { username: `temp-${Date.now()}`, password: 'temporary-password-1' }
  await signIn(page, admin)
  const created = await page.request.post('/api/system/users', { data: { ...user, system_admin: false } })
  expect(created.ok(), await created.text()).toBeTruthy()
  await signOut(page, admin)

  const failures: string[] = []
  page.on('response', res => { if (res.status() === 403) failures.push(res.url()) })
  await signIn(page, user)
  await expect(page.getByRole('heading', { name: 'Choose Your Password' })).toBeVisible()
  expect((await page.request.get('/api/projects')).status()).toBe(403)
  await page.goto('/ui/projects/default/runs')
  await expect(page.getByRole('heading', { name: 'Choose Your Password' })).toBeVisible()
  expect(failures, 'the page asks for nothing it is refused').toEqual([])
  await page.locator('#current-password').fill(user.password)
  await page.locator('#new-password').fill('own-password-1')
  await page.locator('#repeat-password').fill('own-password-2')
  await page.getByRole('button', { name: 'Save Password', exact: true }).click()
  await expect(page.getByText('The passwords are not the same.')).toBeVisible()
  await page.locator('#repeat-password').fill('own-password-1')
  await page.getByRole('button', { name: 'Save Password', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'No Access to This Project' })).toBeVisible()

  await page.getByRole('button', { name: new RegExp(user.username) }).click()
  await page.getByRole('menuitem', { name: 'Change Password', exact: true }).click()
  await page.locator('#current-password').fill('not-my-password')
  await page.locator('#new-password').fill('own-password-3')
  await page.locator('#repeat-password').fill('own-password-3')
  await page.getByRole('button', { name: 'Save Password', exact: true }).click()
  await expect(page.getByText('the current password is not correct')).toBeVisible()
  await page.locator('#current-password').fill('own-password-1')
  await page.getByRole('button', { name: 'Save Password', exact: true }).click()
  await expect(page.getByRole('status')).toContainText('Your password is changed.')
  await signOut(page, user)
  await signIn(page, { ...user, password: 'own-password-3' })
})

test('an admin resets a password, turns an account off, and cannot remove the last admin', async ({ page, browser }) => {
  const user: Account = { username: `managed-${Date.now()}`, password: 'temporary-password-1' }
  await signIn(page, admin)
  expect((await page.request.post('/api/system/users', { data: { ...user, system_admin: false } })).ok()).toBeTruthy()
  const theirs = await (await browser.newContext()).newPage()
  await signIn(theirs, user)

  await openUser(page, user.username)
  await panel(page).getByRole('button', { name: 'Reset Password', exact: true }).click()
  await page.locator('#reset-password').fill('temporary-password-2')
  await page.getByRole('button', { name: 'Save Password', exact: true }).click()
  await expect(page.locator('#reset-password')).toHaveCount(0)
  await theirs.context().clearCookies({ name: 'piper_access' })
  await theirs.goto('/ui/')
  await expect(theirs.getByRole('heading', { name: 'Sign in to piper' })).toBeVisible()

  await panel(page).getByRole('switch', { name: 'Can Sign In' }).click()
  await expect(panel(page).getByText('Disabled', { exact: true })).toBeVisible()
  await tryToSignIn(theirs, { ...user, password: 'temporary-password-2' })
  await expect(theirs.getByRole('alert')).toContainText('account disabled')
  await panel(page).getByRole('switch', { name: 'Can Sign In' }).click()
  await expect(panel(page).getByText('Active', { exact: true })).toBeVisible()
  await tryToSignIn(theirs, { ...user, password: 'temporary-password-2' })
  await expect(theirs.getByRole('heading', { name: 'Choose Your Password' })).toBeVisible()

  await openUser(page, admin.username)
  await expect(panel(page).getByRole('button', { name: 'Reset Password', exact: true })).toHaveCount(0)
  for (const name of ['System Administrator', 'Can Sign In']) {
    await panel(page).getByRole('switch', { name }).click()
    await expect(panel(page).getByRole('alert')).toContainText('only active system admin')
    await expect(panel(page).getByRole('switch', { name })).toBeChecked()
  }
  await panel(page).getByRole('button', { name: `Delete ${admin.username}` }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete User', exact: true }).click()
  await expect(page.getByRole('alertdialog')).toContainText('only active system admin')
  await theirs.context().close()
})
