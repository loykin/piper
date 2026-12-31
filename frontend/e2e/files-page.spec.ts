import { expect, test } from '@playwright/test'

const api = '/api/projects/e2e'
const ui = '/ui/projects/e2e'

test('browse the project store, search, upload, preview, and delete several at once', async ({ page }) => {
  const suffix = Date.now()
  const names = [`files-${suffix}-a`, `files-${suffix}-b`]
  for (const name of names) {
    const put = await page.request.put(`${api}/files/uploads/${name}/model/note.txt`, { data: Buffer.from(`hello ${name}`) })
    expect(put.status()).toBe(204)
  }

  await page.goto(`${ui}/schedules`)
  await page.locator('[data-sidebar="group"]').filter({ hasText: /^Data/ }).getByRole('button', { name: 'Files', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Files', exact: true })).toBeVisible()
  await page.getByText('uploads', { exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`${ui}/files/uploads$`))

  // The search box finds the names that contain the text; folders open one level at a time.
  const search = page.getByPlaceholder('Search this folder…')
  await search.fill(names[1].slice(3))
  await expect(page.getByText(names[1], { exact: true })).toBeVisible()
  await expect(page.getByText(names[0], { exact: true })).toHaveCount(0)
  await search.fill(names[0])
  await page.getByText(names[0], { exact: true }).click()
  await page.getByText('model', { exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`${ui}/files/uploads/${names[0]}/model$`))
  await page.getByText('note.txt', { exact: true }).click()
  await expect(page.getByRole('dialog')).toContainText(`hello ${names[0]}`)
  await page.keyboard.press('Escape')

  // Upload puts the files into the open folder.
  await page.getByLabel('Files to Upload').setInputFiles([
    { name: 'extra 1.txt', mimeType: 'text/plain', buffer: Buffer.from('one') },
    { name: 'extra 2.txt', mimeType: 'text/plain', buffer: Buffer.from('two') },
  ])
  await expect(page.getByText('extra 1.txt', { exact: true })).toBeVisible()
  await expect(page.getByText('extra 2.txt', { exact: true })).toBeVisible()
  expect(await (await page.request.get(`${api}/files/uploads/${names[0]}/model/extra%201.txt`)).text()).toBe('one')
  // A folder of uploads is a model: there is no other record of it.
  expect((await (await page.request.get(`${api}/uploads/${names[0]}`)).json() as { file_count: number }).file_count).toBe(3)

  // A crumb leads back, and one answer reports what could not be deleted.
  await page.locator('[data-slot="breadcrumb-list"]').getByRole('link', { name: 'uploads', exact: true }).click()
  await search.fill(`files-${suffix}`)
  await expect(page.getByRole('row', { name: new RegExp(suffix.toString()) })).toHaveCount(2)
  const refused = 'the store did not answer'
  await page.route(`**${api}/files/uploads/${names[1]}/**`, route =>
    route.request().method() === 'DELETE' ? route.fulfill({ status: 500, json: { error: refused } }) : route.continue())
  for (const name of names) await page.getByRole('row', { name: new RegExp(name) }).getByRole('checkbox').click()
  await page.getByRole('button', { name: 'Delete Selected (2)' }).click()
  const dialog = page.getByRole('alertdialog')
  for (const name of names) await expect(dialog).toContainText(name)
  await expect(dialog).toContainText('cannot be undone')
  await dialog.getByRole('button', { name: 'Delete Selection', exact: true }).click()
  await expect(dialog).toContainText(refused)
  await expect(page.getByRole('row', { name: new RegExp(names[0]), includeHidden: true })).toHaveCount(0)

  // Confirming again deletes the rest: what is already gone is not an error.
  await page.unroute(`**${api}/files/uploads/${names[1]}/**`)
  await dialog.getByRole('button', { name: 'Delete Selection', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByText('No files match.')).toBeVisible()
  expect((await page.request.get(`${api}/uploads/${names[1]}`)).status()).toBe(404)
})
