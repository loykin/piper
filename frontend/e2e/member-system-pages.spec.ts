import { expect, test } from '@playwright/test'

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
