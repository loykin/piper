import { expect, test } from '@playwright/test'

// Agent Access → Connect in trusted mode (authentication off): the server issues
// no agent tokens, so the tab shows the endpoint and client setup without an
// Authorization header and never calls the token API.

const uiBase = '/ui/projects/e2e'

test('trusted mode shows the endpoint and setup without a token', async ({ page }) => {
  const tokenCalls: string[] = []
  page.on('request', request => {
    if (request.url().includes('/agent-tokens')) tokenCalls.push(request.url())
  })

  await page.goto(`${uiBase}/schedules`)
  await page.getByRole('button', { name: 'Agent Access', exact: true }).click()
  await expect(page).toHaveURL(/\/ui\/projects\/e2e\/agents$/)
  await page.getByText('Connect an agent from the').getByRole('button', { name: 'Connect tab' }).click()
  await expect(page).toHaveURL(/tab=connect/)

  const main = page.getByRole('main')
  await expect(main.getByText('This server has no authentication')).toBeVisible()
  const endpoint = new URL('/api/projects/e2e/mcp', page.url()).toString()
  await expect(main.getByText(endpoint, { exact: true })).toBeVisible()
  await expect(main.getByText(`claude mcp add --transport http piper-e2e ${endpoint}`, { exact: true })).toBeVisible()
  for (const client of ['.mcp.json', 'Claude Desktop']) {
    await main.getByRole('tab', { name: client }).click()
    await expect(main.locator('pre').last()).toContainText('"piper-e2e"')
  }
  await expect(main).not.toContainText('Authorization')
  await expect(main).not.toContainText('Bearer')
  await expect(main.getByRole('button', { name: 'New Token', exact: true })).toHaveCount(0)

  // The create page exists only where the server issues tokens.
  await page.goto(`${uiBase}/agents/tokens/new`)
  await expect(page.getByRole('heading', { name: 'Not Available on This Server' })).toBeVisible()
  // The old route is gone.
  await page.goto(`${uiBase}/notebook-executions`)
  await expect(page.getByRole('heading', { name: 'Page Not Found' })).toBeVisible()

  expect(tokenCalls).toEqual([])
})
