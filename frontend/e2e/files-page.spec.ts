import { expect, test } from '@playwright/test'

const api = '/api/projects/e2e'
const ui = '/ui/projects/e2e'

test('browse the project store, preview a file, and delete several at once', async ({ page }) => {
  const suffix = Date.now()
  const names = [`files-a-${suffix}`, `files-b-${suffix}`]
  const ids: string[] = []
  for (const name of names) {
    const created = await page.request.post(`${api}/uploads`, {
      multipart: { name, files: { name: 'model/note.txt', mimeType: 'text/plain', buffer: Buffer.from(`hello ${name}`) } },
    })
    expect(created.status()).toBe(201)
    ids.push((await created.json() as { id: string }).id)
  }

  await page.goto(`${ui}/schedules`)
  await page.locator('[data-sidebar="group"]').filter({ hasText: /^Data/ }).getByRole('button', { name: 'Files', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Files', exact: true })).toBeVisible()
  // The project's own folders are places, not files to delete.
  await expect(page.getByRole('checkbox')).toHaveCount(0)
  await page.getByText('uploads', { exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`${ui}/files/uploads$`))

  // An upload's folder shows its name; its files are one level at a time.
  await page.getByPlaceholder('Search files…').fill(String(suffix))
  await expect(page.getByRole('row', { name: new RegExp(names[1]) })).toBeVisible()
  await page.getByText(names[0], { exact: true }).click()
  await page.getByText('model', { exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`${ui}/files/uploads/${ids[0]}/model$`))
  await page.getByText('note.txt', { exact: true }).click()
  await expect(page.getByRole('dialog')).toContainText(`hello ${names[0]}`)
  await page.keyboard.press('Escape')

  // A crumb leads back, and one answer reports what could not be deleted.
  await page.locator('[data-slot="breadcrumb-list"]').getByRole('link', { name: 'uploads', exact: true }).click()
  await page.getByPlaceholder('Search files…').fill(String(suffix))
  await expect(page.getByRole('row', { name: new RegExp(suffix.toString()) })).toHaveCount(2)
  const refused = 'service "live" uses upload'
  await page.route(`**${api}/files/uploads/${ids[1]}/**`, route =>
    route.request().method() === 'DELETE' ? route.fulfill({ status: 409, json: { error: refused } }) : route.continue())
  for (const name of names) await page.getByRole('row', { name: new RegExp(name) }).getByRole('checkbox').click()
  await page.getByRole('button', { name: 'Delete Selected (2)' }).click()
  const dialog = page.getByRole('alertdialog')
  for (const name of names) await expect(dialog).toContainText(name)
  await expect(dialog).toContainText('cannot be undone')
  await dialog.getByRole('button', { name: 'Delete Selection', exact: true }).click()
  await expect(dialog).toContainText(refused)
  await expect(page.getByRole('row', { name: new RegExp(names[0]), includeHidden: true })).toHaveCount(0)

  // Confirming again deletes the rest: what is already gone is not an error.
  await page.unroute(`**${api}/files/uploads/${ids[1]}/**`)
  await dialog.getByRole('button', { name: 'Delete Selection', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByText('No files here.')).toBeVisible()
  expect((await page.request.get(`${api}/uploads/${names[1]}`)).status()).toBe(404)
})
