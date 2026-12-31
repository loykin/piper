import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { answerList } from './mock'

const api = 'http://127.0.0.1:18080/api/projects/e2e'
const ui = '/ui/projects/e2e'
const pixel = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=='

// The report tries what a page of another site could try: to read the page
// around it. It says whether that worked.
const report = `<h1>Report</h1><p id=o></p><script>let r="open";try{parent.document.title}catch{r="apart"}document.getElementById("o").textContent=r</script>`

async function preview(page: Page, file: string) {
  await page.getByText(file, { exact: true }).locator('..').getByRole('button', { name: 'Preview' }).click()
  return page.getByRole('dialog')
}

/** The id of a finished run whose one step ran `script`, in the folder of its output `out`. */
async function finishedRun(request: APIRequestContext, name: string, script: string[]): Promise<string> {
  const created = await request.post(`${api}/runs`, { data: { yaml: `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: ${name}
spec:
  steps:
    - name: train
      run:
        command:
          - sh
          - -c
          - |
            mkdir "$PIPER_OUTPUT_DIR/out" && cd "$PIPER_OUTPUT_DIR/out"
${script.map(line => `            ${line}`).join('\n')}
      outputs:
        - name: out
          path: out
` } })
  expect(created.ok(), await created.text()).toBeTruthy()
  const id = ((await created.json()) as { run_id: string }).run_id
  await expect.poll(async () => (await (await request.get(`${api}/runs/${id}`)).json()).run.status, { timeout: 30_000 }).toBe('success')
  return id
}

test('Preview shows a report, an image, a table and text of a run', async ({ page, request }) => {
  const id = await finishedRun(request, 'file-preview', [
    `printf '%s' '${report}' > report.html`,
    `printf '%s' '${pixel}' | base64 -d > plot.png`,
    `printf 'name,score\\n"a, b",0.9\\n' > scores.csv`,
    'echo plain text > notes.txt',
  ])

  await page.goto(`${ui}/runs/${id}`)
  const frame = (await preview(page, 'report.html')).frameLocator('iframe')
  await expect(frame.getByRole('heading', { name: 'Report' })).toBeVisible()
  await expect(frame.locator('#o')).toHaveText('apart')
  // Wide enough to read a report: the dialog has the width this page asks for.
  expect((await page.getByRole('dialog').boundingBox())!.width).toBeGreaterThan(800)
  await page.keyboard.press('Escape')

  const image = (await preview(page, 'plot.png')).getByRole('img')
  await expect.poll(() => image.evaluate(el => (el as unknown as { naturalWidth: number }).naturalWidth)).toBe(1)
  await page.keyboard.press('Escape')

  const table = await preview(page, 'scores.csv')
  await expect(table.getByRole('columnheader', { name: 'score' })).toBeVisible()
  await expect(table.getByRole('cell', { name: 'a, b' })).toBeVisible()
  await page.keyboard.press('Escape')

  await expect(await preview(page, 'notes.txt')).toContainText('plain text')
  await page.keyboard.press('Escape')

  // No event file, no button.
  await expect(page.getByRole('button', { name: 'Deploy train/out' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'TensorBoard train/out' })).toHaveCount(0)
})

test('Preview shows a notebook by its cells and runs nothing in it', async ({ page, request }) => {
  const evil = `<script>parent.document.title = 'ran'</script><img src="https://notebook.invalid/x.png" onerror="parent.document.title='ran'">`
  const notebook = { nbformat: 4, nbformat_minor: 5, metadata: {}, cells: [
    { cell_type: 'markdown', metadata: {}, source: ['# Fit report\n', '\n', '| a | b |\n|---|---|\n| 1 | 2 |\n', '\n', `${evil}\n\n![remote](https://notebook.invalid/y.png)\n\n![odd](https://notebook.invalid/caf%E9.png)\n\n[bad](javascript:alert(1))`] },
    { cell_type: 'code', metadata: { tags: ['injected-parameters'] }, execution_count: 2, source: 'lr = 0.03', outputs: [
      { output_type: 'stream', name: 'stdout', text: ['loss 0.0599\n'] },
      { output_type: 'display_data', metadata: {}, data: { 'image/png': pixel, 'text/plain': '<Figure>' } },
      { output_type: 'execute_result', metadata: {}, execution_count: 2, data: { 'text/html': `<table><tr><td>accuracy</td><td>0.9464</td></tr></table>${evil}`, 'text/plain': 'x' } },
      { output_type: 'error', ename: 'ValueError', evalue: 'too big', traceback: ['\u001b[0;31mValueError\u001b[0m: too big'] },
    ] },
  ] }
  const encoded = Buffer.from(JSON.stringify(notebook)).toString('base64')
  const id = await finishedRun(request, 'notebook-preview', [
    `printf '%s' '${encoded}' | base64 -d > executed.ipynb`,
    'echo broken > broken.ipynb',
  ])
  // The browser reports what the policy stopped as a failed request; anything else was sent.
  const outside: (string | undefined)[] = []
  page.on('requestfailed', sent => { if (sent.url().includes('notebook.invalid')) outside.push(sent.failure()?.errorText) })

  await page.goto(`${ui}/runs/${id}`)
  const title = await page.title()
  const dialog = await preview(page, 'executed.ipynb')
  await expect(dialog.getByRole('heading', { name: 'Fit report' })).toBeVisible()
  await expect(dialog.getByRole('cell', { name: '2', exact: true })).toBeVisible()
  await expect(dialog.getByText('[2] injected-parameters')).toBeVisible()
  await expect(dialog.getByText('lr = 0.03')).toBeVisible()
  await expect(dialog.getByText('loss 0.0599')).toBeVisible()
  await expect(dialog.getByText('ValueError: too big')).toBeVisible()
  await expect(dialog.getByText('[Picture not in this file: remote]')).toBeVisible()
  await expect(dialog.getByText('[Picture not in this file: odd]')).toBeVisible()
  const image = dialog.getByRole('img', { name: 'Cell output' })
  expect(await image.evaluate(el => (el as unknown as { naturalWidth: number }).naturalWidth)).toBe(1)
  await expect(dialog.frameLocator('iframe').getByText('0.9464')).toBeVisible()
  await expect(dialog.getByText(/a preview does not run/)).toBeVisible()
  expect(await dialog.locator('a', { hasText: 'bad' }).getAttribute('href')).not.toContain('javascript')
  expect(await page.title()).toBe(title)
  expect(outside).toEqual(['csp'])
  await page.keyboard.press('Escape')

  await expect(await preview(page, 'broken.ipynb')).toContainText('not a readable notebook')
})

test('an artifact with TensorBoard logs starts one, which is not a service', async ({ page, request }) => {
  const id = await finishedRun(request, 'tensorboard-logs', ['echo x > events.out.tfevents.1.host'])
  await page.goto(`${ui}/runs/${id}`)
  await page.getByRole('button', { name: 'TensorBoard train/out' }).click()
  await expect(page.getByRole('heading', { name: 'Start TensorBoard', exact: true })).toBeVisible()
  await expect(page.getByRole('textbox', { name: 'Name', exact: true })).toHaveValue('tensorboard-logs')
  await expect(page.locator('#tensorboard-artifact')).toContainText('out')
  await expect(page.locator('#tensorboard-run')).toContainText(id)

  // TensorBoard itself is not installed here: a file server stands in for it, over a
  // link that a prepare line makes in the server's own work directory.
  const editor = (label: string) => page.getByText(label, { exact: true }).locator('..').locator('.cm-content')
  await editor('Prepare').fill('ln -s "$PIPER_LOG_DIR" files')
  await editor('Command').fill(['python3', '-m', 'http.server', '$PIPER_SERVICE_PORT', '--bind', '127.0.0.1', '--directory', 'files'].join('\n'))
  await page.getByRole('button', { name: 'Start TensorBoard', exact: true }).click()

  const row = page.getByRole('row').filter({ hasText: 'tensorboard-logs' })
  await expect(row).toContainText(id)
  const open = row.getByRole('link', { name: 'Open', exact: true })
  await expect(open).toBeVisible({ timeout: 20_000 })
  const shown = await request.get(`http://127.0.0.1:18080${await open.getAttribute('href')}`)
  expect(await shown.text()).toContain('events.out.tfevents.1.host')

  await page.goto(`${ui}/serving`)
  await expect(page.getByRole('button', { name: 'Deploy Service', exact: true })).toBeVisible()
  await expect(page.getByRole('row').filter({ hasText: 'tensorboard-logs' })).toHaveCount(0)

  await page.goto(`${ui}/tensorboards`)
  await row.getByRole('button', { name: 'Delete', exact: true }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete TensorBoard', exact: true }).click()
  await expect(row).toHaveCount(0)
})

test('the notebook form names the key a credential variable still needs', async ({ page }) => {
  const db = {
    name: 'db', kind: 'generic', keys: ['password'], disabled: false, created_at: '2026-10-21T00:00:00Z', updated_at: '2026-10-21T00:00:00Z',
  }
  await page.route(url => url.pathname === '/api/projects/e2e/credentials', route => answerList(route, [db]))
  await page.route(url => url.pathname === '/api/projects/e2e/credentials/db', route => route.fulfill({ json: db }))
  let submitted = 0
  await page.route('**/api/projects/e2e/notebooks', route => {
    if (route.request().method() === 'POST') submitted++
    return route.fallback()
  })
  await page.goto(`${ui}/notebooks/new`)
  await page.getByLabel('Server Name').fill('needs-key')
  await page.getByRole('button', { name: 'Add', exact: true }).click()
  await page.getByPlaceholder('ENV_NAME').fill('DB_PASSWORD')
  await page.getByRole('combobox').filter({ hasText: 'Value' }).click()
  await page.getByRole('option', { name: 'Credential' }).click()
  await page.getByRole('combobox').filter({ hasText: 'Select credential' }).click()
  await page.getByRole('option', { name: 'db' }).click()
  await page.getByRole('button', { name: /^(Create|Launch|Start)/ }).click()
  await expect(page.getByText('Environment variable DB_PASSWORD needs a key of credential db.')).toBeVisible()
  expect(submitted).toBe(0)

  // The YAML of the unfinished form still has the variable, with its empty key.
  await page.getByRole('tab', { name: 'YAML', exact: true }).click()
  await expect(page.locator('.cm-content')).toContainText('DB_PASSWORD')
  await expect(page.locator('.cm-content')).toContainText('key: ""')
  await page.getByRole('tab', { name: 'Form', exact: true }).click()

  await page.getByRole('combobox').filter({ hasText: 'Select key' }).click()
  await page.getByRole('option', { name: 'password' }).click()
  await expect(page.getByText(/needs a key/)).toHaveCount(0)
})
