import { expect, request, type Page } from '@playwright/test'

// Shared by the auth-mode specs. They run in one server process on one fresh
// database (playwright.auth.config.ts), so every helper works whether or not
// an earlier spec already bootstrapped the admin account.

export interface Account { username: string; password: string }

export const admin: Account = { username: 'e2e-admin', password: 'e2e-admin-password-1' }

/**
 * Signs in through the login screen; for the admin on a fresh database it
 * creates the account first. Stays on the page when it is already at the
 * login screen, so a sign-out → sign-in keeps the same tab state.
 */
export async function signIn(page: Page, account: Account = admin) {
  if (!new URL(page.url(), 'http://x').pathname.endsWith('/ui/login')) await page.goto('/ui/login')
  const heading = page.getByRole('heading', { name: /Create the admin account|Sign in to piper/ })
  await expect(heading).toBeVisible()
  const bootstrap = (await heading.textContent())?.includes('Create the admin account')
  await page.locator('#username').fill(account.username)
  await page.locator('#password').fill(account.password)
  await page.getByRole('button', { name: bootstrap ? 'Create Admin Account' : 'Sign In', exact: true }).click()
  await expect(page).not.toHaveURL(/\/login/)
}

/** Signs out from the sidebar's account menu and waits for the login screen. */
export async function signOut(page: Page, account: Account) {
  await page.getByRole('button', { name: new RegExp(account.username) }).click()
  await page.getByRole('menuitem', { name: 'Sign Out', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Sign in to piper' })).toBeVisible()
}

/**
 * Creates a user through the API (the caller must be signed in as admin) who
 * has already chosen their own password; returns its id.
 */
export async function createUserViaAPI(page: Page, account: Account): Promise<string> {
  const temporary = `temporary-${account.password}`
  const res = await page.request.post('/api/system/users', {
    data: { username: account.username, password: temporary, system_admin: false },
  })
  expect(res.ok(), await res.text()).toBeTruthy()
  const own = await request.newContext({ baseURL: new URL(page.url()).origin })
  const signedIn = await own.post('/api/auth/login', { data: { username: account.username, password: temporary } })
  expect(signedIn.ok(), await signedIn.text()).toBeTruthy()
  const changed = await own.post('/api/auth/password', { data: { current_password: temporary, new_password: account.password } })
  expect(changed.ok(), await changed.text()).toBeTruthy()
  await own.dispose()
  return (await res.json() as { id: string }).id
}

/** Adds a user to a project with a role through the API (as admin). */
export async function addMemberViaAPI(page: Page, projectId: string, username: string, role: 'viewer' | 'member' | 'admin') {
  const res = await page.request.post(`/api/projects/${projectId}/members`, { data: { username, role } })
  expect(res.ok(), await res.text()).toBeTruthy()
}
