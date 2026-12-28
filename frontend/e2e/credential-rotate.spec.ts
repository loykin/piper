import { expect, test } from '@playwright/test'

test('Rotate says which keys the credential has and that it replaces them all', async ({ page }) => {
  const name = `rotate-${Date.now()}`
  const created = await page.request.post('http://127.0.0.1:18080/api/projects/e2e/credentials', {
    data: { name, kind: 'generic', data: { user: 'u', password: 'p' } },
  })
  expect(created.status()).toBe(201)

  await page.goto(`/ui/projects/e2e/credentials/${name}/rotate`)
  await expect(page.getByText(/a key you leave out is removed.*Current keys: password, user\./)).toBeVisible()
})
