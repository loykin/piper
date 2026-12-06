import { expect, test, type Page } from '@playwright/test'

const backend = 'http://127.0.0.1:18080'
const projectID = 'e2e'
const projectBase = `/api/projects/${projectID}`
const uiBase = `/ui/projects/${projectID}`

const pipelineYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: frontend-mixed
spec:
  steps:
    - name: prepare-data
      run:
        command:
          - sh
          - -c
          - 'printf "{\\"multiplier\\":3,\\"values\\":[1,2,3,4]}\\\\n" > "$PIPER_OUTPUT_DIR/seed.json"'
      outputs:
        - name: seed
          path: seed.json
    - name: build-features
      depends_on: [prepare-data]
      run:
        path: notebooks/build_features.ipynb
        deps:
          - support
        # The editor's Notebook template for a baremetal installation: the
        # step builds its own venv and kernel (taskTemplate in editorModel.ts).
        prepare:
          - ["sh", "-c", "python3 -m venv .venv"]
          - ["sh", "-c", ".venv/bin/python -m pip install -q papermill ipykernel"]
          - ["sh", "-c", ".venv/bin/python -m ipykernel install --prefix .venv --name piper-step"]
        command:
          - sh
          - -c
          - '.venv/bin/papermill -k piper-step --log-output "$PIPER_SCRIPT_PATH" "$PIPER_OUTPUT_DIR/executed.ipynb" -f "$PIPER_PARAMS_FILE"'
      inputs:
        - name: seed
          from: prepare-data/seed
      outputs:
        - name: features
          path: features.json
    - name: summarize
      depends_on: [build-features]
      run:
        path: scripts/summarize.py
        deps:
          - support
        command:
          - sh
          - -c
          - 'PYTHONPATH="$PWD" python3 "$PIPER_SCRIPT_PATH"'
      inputs:
        - name: features
          from: build-features/features
      outputs:
        - name: summary
          path: summary.json
`

async function replaceYaml(page: Page, yaml: string) {
  const editor = page.locator('.cm-content')
  await editor.click()
  await page.keyboard.press('ControlOrMeta+A')
  await page.keyboard.insertText(yaml)
}

test('submits and runs a mixed template with dependency files in S3', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=notebook-volume&volume=frontend-e2e-volume&name=frontend-mixed`)
  await expect(page.getByRole('heading', { name: 'New Template' })).toBeVisible()
  await expect(page.getByText('Frontend E2E Workspace')).toBeVisible()

  await page.getByRole('tab', { name: 'YAML' }).click()
  await replaceYaml(page, pipelineYAML)
  await page.getByRole('button', { name: 'Apply YAML to Graph' }).click()

  await page.getByRole('tab', { name: 'YAML' }).click()
  await expect(page.locator('.cm-content')).toContainText('notebooks/build_features.ipynb')
  // CodeMirror renders only the lines in view; summarize.py is checked below
  // through the snapshot keys instead.
  await expect(page.locator('.cm-content')).toContainText('support')

  await page.getByRole('button', { name: 'Submit' }).click()
  await expect(page.getByRole('heading', { name: 'Submit Pipeline Template' })).toBeVisible()
  await page.getByRole('button', { name: 'Submit Template' }).click()
  await page.waitForURL(new RegExp(`/ui/projects/${projectID}/pipelines\\?name=frontend-mixed`))

  const templatesResponse = await page.request.get(
    `${backend}${projectBase}/pipeline-templates?name=frontend-mixed`,
  )
  expect(templatesResponse.ok()).toBeTruthy()
  const templates = await templatesResponse.json() as Array<{ id: string; snapshot_id: string }>
  expect(templates).toHaveLength(1)

  // No API lists a snapshot's files, so the check reads the store directly
  // (internal/objectkey: projects/<p>/snapshots/<id>/).
  const snapshotPrefix = `projects/${projectID}/snapshots/${templates[0].snapshot_id}/`
  const snapshotResponse = await page.request.get(
    `${backend}/e2e/objects?prefix=${encodeURIComponent(snapshotPrefix)}`,
  )
  const snapshotKeys = await snapshotResponse.json() as string[]
  expect(snapshotKeys).toEqual(expect.arrayContaining([
    `${snapshotPrefix}notebooks/build_features.ipynb`,
    `${snapshotPrefix}scripts/summarize.py`,
    `${snapshotPrefix}support/math_utils.py`,
    `${snapshotPrefix}support/summary_utils.py`,
  ]))

  await page.getByRole('row', { name: /frontend-mixed.*1 version/ }).getByRole('button', { name: 'Expand group' }).click()
  await page.getByRole('row', { name: /v1/ }).getByRole('button', { name: 'Run' }).click()
  await page.waitForURL(new RegExp(`/ui/projects/${projectID}/runs/[^/]+$`))
  const runID = page.url().split('/').pop()!

  await expect.poll(async () => {
    const response = await page.request.get(`${backend}${projectBase}/runs/${runID}`)
    const body = await response.json() as { run: { status: string } }
    return body.run.status
  }, { timeout: 90_000 }).toBe('success')

  const summaryResponse = await page.request.get(
    `${backend}${projectBase}/runs/${runID}/artifacts/summarize/summary/summary.json`,
  )
  expect(summaryResponse.ok()).toBeTruthy()
  expect(await summaryResponse.json()).toEqual({
    count: 4,
    sum: 30,
    source: 'frontend-template',
  })

  // Exercise the rendered artifact controls too. A direct API request can
  // pass even when the UI builds a malformed project-scoped URL.
  await page.reload()
  const summaryRow = page.getByText('summary.json', { exact: true }).locator('..')
  const download = summaryRow.getByRole('link', { name: 'Download' })
  await expect(download).toHaveAttribute(
    'href',
    `${projectBase}/runs/${runID}/artifacts/summarize/summary/summary.json`,
  )
  await summaryRow.getByRole('button', { name: 'Preview' }).click()
  await expect(page.getByRole('dialog')).toContainText('summarize/summary/summary.json')
  await expect(page.getByRole('dialog')).toContainText('"count": 4')
})

test('never discards YAML-only fields during tab changes or submit', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=none&name=yaml-lossless`)
  await expect(page.getByRole('heading', { name: 'New Template' })).toBeVisible()
  await page.getByRole('tab', { name: 'YAML' }).click()

  const supportedYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: yaml-tab-roundtrip
spec:
  steps:
    - name: task-1
      run:
        command: [echo, roundtrip]
`
  await replaceYaml(page, supportedYAML)
  await page.getByRole('tab', { name: 'Design' }).click()
  await expect(page.getByRole('tab', { name: 'Design' })).toHaveAttribute('aria-selected', 'true')
  await page.getByRole('tab', { name: 'YAML' }).click()
  await expect(page.locator('.cm-content')).toContainText('yaml-tab-roundtrip')
  await expect(page.locator('.cm-content')).toContainText('roundtrip')

  const workerYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: yaml-worker-rejected
spec:
  defaults:
    driver:
      placement:
        runtime: baremetal
        worker: legacy-worker
  steps:
    - name: task-1
      run:
        command: [echo, ok]
`
  await replaceYaml(page, workerYAML)
  await expect(page.getByText(/Design cannot preserve/).first()).toBeVisible()
  await page.getByRole('tab', { name: 'Design' }).click()
  await expect(page.getByRole('tab', { name: 'YAML' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.locator('.cm-content')).toContainText('worker: legacy-worker')
  await page.getByRole('button', { name: 'Submit' }).click()
  await page.getByRole('button', { name: 'Submit Template' }).click()
  await expect(page.getByText(/field worker not found/).last()).toBeVisible()
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click()
  await expect(page.getByText(/field worker not found/)).not.toBeVisible()

  await replaceYaml(page, 'apiVersion: piper/v1\nkind: Pipeline\nspec: [')
  await page.getByRole('tab', { name: 'Design' }).click()
  await expect(page.getByRole('tab', { name: 'YAML' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.locator('.cm-content')).toContainText('spec: [')

  const timeoutYAML = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: yaml-lossless
spec:
  steps:
    - name: task-1
      options:
        timeout: 15
      run:
        command: [echo, ok]
`
  await replaceYaml(page, timeoutYAML)
  await expect(page.getByText(/Design cannot preserve/).first()).toBeVisible()
  await page.getByRole('button', { name: 'Submit' }).click()
  await expect(page.getByRole('heading', { name: 'Submit Pipeline Template' })).toBeVisible()
  await page.getByRole('button', { name: 'Submit Template' }).click()
  await page.waitForURL(new RegExp(`/ui/projects/${projectID}/pipelines\\?name=yaml-lossless`))

  const templatesResponse = await page.request.get(
    `${backend}${projectBase}/pipeline-templates?name=yaml-lossless`,
  )
  expect(templatesResponse.ok()).toBeTruthy()
  const templates = await templatesResponse.json() as Array<{ id: string; yaml: string }>
  expect(templates).toHaveLength(1)
  expect(templates[0].yaml).toContain('timeout: 15')

  await page.goto(
    `${uiBase}/pipelines/editor?name=yaml-lossless&from_version=${templates[0].id}`,
  )
  await expect(page.getByRole('tab', { name: 'YAML' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.locator('.cm-content')).toContainText('timeout: 15')
})

// "Local Directory" and "Object Store Prefix" asked for a root path that
// nothing ever used; commands-only pipelines now say so. Changing the Source
// Type and then failing validation is also the path that once crashed submit
// (a field named `root`, which react-hook-form reserves).
test('source setup offers only real source types', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor`)
  await page.locator('#pipeline-source-type').click()
  await expect(page.getByRole('option')).toHaveText(['Notebook Volume', 'Git Repository', 'None (commands only)'])
  await page.getByRole('option', { name: 'Git Repository' }).click()
  await page.getByRole('button', { name: 'Start Editing', exact: true }).click()
  await expect(page.getByText('Repository URL is required.')).toBeVisible()
  expect(new URL(page.url()).search).toBe('')

  await page.locator('#pipeline-source-type').click()
  await page.getByRole('option', { name: 'None (commands only)' }).click()
  await page.getByRole('button', { name: 'Start Editing', exact: true }).click()
  await expect(page).toHaveURL(/source=none/)
  await expect(page.getByText('None — commands only')).toBeVisible()
})
