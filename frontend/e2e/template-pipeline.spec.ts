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
        # step builds a venv and kernel that later runs reuse (taskTemplate in
        # editorModel.ts).
        prepare:
          - ["sh", "-c", "python3 -m venv \\"$PIPER_PREPARED_DIR\\"/.venv"]
          - ["sh", "-c", "\\"$PIPER_PREPARED_DIR\\"/.venv/bin/python -m pip install -q papermill ipykernel"]
          - ["sh", "-c", "\\"$PIPER_PREPARED_DIR\\"/.venv/bin/python -m ipykernel install --prefix \\"$PIPER_PREPARED_DIR\\"/.venv --name piper-step"]
        reuse_prepare: true
        command:
          - sh
          - -c
          - '"$PIPER_PREPARED_DIR"/.venv/bin/papermill -k piper-step --log-output "$PIPER_SCRIPT_PATH" "$PIPER_OUTPUT_DIR/executed.ipynb" -f "$PIPER_PARAMS_FILE"'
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

// The Command field is the last editor on the page; Prepare is above it.
async function replaceLastEditor(page: Page, text: string) {
  await page.locator('.cm-content').last().click()
  await page.keyboard.press('ControlOrMeta+A')
  await page.keyboard.insertText(text)
}

// A task opens in the editor pane on a click in the canvas, which may
// still be moving its nodes into view.
async function openLastTask(page: Page) {
  await expect(async () => {
    await page.locator('.react-flow__node').last().click()
    await expect(page.getByRole('button', { name: 'Delete Task', exact: true })).toBeVisible({ timeout: 1000 })
  }).toPass()
}

test('submits and runs a mixed template with dependency files in S3', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=notebook-volume&volume=frontend-e2e-volume&name=frontend-mixed`)
  await expect(page.getByRole('heading', { name: 'New Template' })).toBeVisible()
  await expect(page.getByText('Frontend E2E Workspace')).toBeVisible()

  await page.getByRole('tab', { name: 'YAML' }).click()
  await replaceYaml(page, pipelineYAML)
  await page.getByRole('tab', { name: 'Design' }).click()
  await expect(page.getByRole('tab', { name: 'Design' })).toHaveAttribute('aria-selected', 'true')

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
  const templates = await templatesResponse.json() as Array<{ id: string }>
  expect(templates).toHaveLength(1)

  // The check reads every key of the snapshot, so it asks the store directly
  // (internal/objectkey: projects/<p>/snapshots/<name>/<version id>/).
  const snapshotPrefix = `projects/${projectID}/snapshots/frontend-mixed/${templates[0].id}/`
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
  await page.getByRole('button', { name: 'Start Run', exact: true }).click()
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

const commented = (name: string) => `# owner: data team
kind: Pipeline
apiVersion: piper/v1
metadata:
  name: ${name}   # shown in the list
spec:
  steps:
    # the only step
    - name: train
      run:
        prepare:
          - [sh, -c, 'true']
        command: [echo, "hello"]
      params: {lr: 0.10}
`

/** Stores `yaml` as a template's first version and opens New Version on it, in Design. */
async function openNewVersion(page: Page, name: string, yaml: string) {
  const created = await page.request.post(`${backend}${projectBase}/pipeline-templates`, { data: { yaml } })
  expect(created.ok(), await created.text()).toBeTruthy()
  await page.goto(`${uiBase}/pipelines?name=${name}`)
  await page.getByRole('row', { name: new RegExp(name) }).first().getByRole('button', { name: 'Expand group' }).click()
  await page.getByRole('row', { name: /v1\b/ }).getByRole('button', { name: 'New Version' }).click()
  await expect(page.getByRole('tab', { name: 'Design' })).toHaveAttribute('aria-selected', 'true')
}

async function submitVersion(page: Page, name: string) {
  await page.getByRole('button', { name: 'Submit', exact: true }).click()
  await page.getByRole('button', { name: 'Submit Template' }).click()
  await page.waitForURL(new RegExp(`/pipelines\\?name=${name}`))
  const response = await page.request.get(`${backend}${projectBase}/pipeline-templates?name=${name}`)
  const versions = await response.json() as Array<{ version: number; yaml: string }>
  return versions.find(v => v.version === 2)!.yaml
}

// Opening a task mounts every field of it, which must not count as an edit.
test('a new version is submitted as it was stored when nothing is edited', async ({ page }) => {
  const name = `kept-text-${Date.now()}`
  await openNewVersion(page, name, commented(name))
  await openLastTask(page)
  await page.getByRole('tab', { name: 'YAML' }).click()
  await page.getByRole('tab', { name: 'Design' }).click()
  await openLastTask(page)
  expect(await submitVersion(page, name)).toBe(commented(name))
})

test('Design says that an edit rewrites the YAML before the first one does', async ({ page }) => {
  const name = `rewritten-${Date.now()}`
  const notice = page.getByText(/An edit here rewrites the YAML and drops its comments/)
  await openNewVersion(page, name, commented(name))
  await openLastTask(page)
  await expect(notice).toBeVisible()
  await page.getByPlaceholder('500m').fill('250m')
  await expect(notice).toHaveCount(0)
  const yaml = await submitVersion(page, name)
  expect(yaml).toContain('cpu: "250m"')
  expect(yaml).not.toContain('#')
})

// The notice goes away with the edit, which the click itself commits.
test('one click on the YAML tab opens it while a task name is typed', async ({ page }) => {
  const name = `half-typed-${Date.now()}`
  await openNewVersion(page, name, commented(name))
  await openLastTask(page)
  await page.getByRole('textbox', { name: 'Task Name', exact: true }).fill('fit')
  await page.getByRole('tab', { name: 'YAML' }).click()
  await expect(page.getByRole('tab', { name: 'YAML' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.locator('.cm-content').first()).toContainText('name: "fit"')
})

// Design's model of such a text is incomplete, so only the server judges it.
test('a text Design cannot represent is submitted as typed from the YAML tab', async ({ page }) => {
  const name = `merged-${Date.now()}`
  const yaml = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: ${name}
spec:
  steps:
    - &base
      name: prep
      run: {command: [echo, hi]}
    - <<: *base
      name: fit
`
  await page.goto(`${uiBase}/pipelines/editor?source=none&name=merged`)
  await page.getByRole('tab', { name: 'YAML' }).click()
  await replaceYaml(page, yaml)
  await expect(page.getByText(/Design cannot preserve/)).toBeVisible()
  await page.getByRole('button', { name: 'Submit', exact: true }).click()
  await page.getByRole('button', { name: 'Submit Template' }).click()
  await page.waitForURL(new RegExp(`/pipelines\\?name=${name}`))
  const response = await page.request.get(`${backend}${projectBase}/pipeline-templates?name=${name}`)
  expect((await response.json() as Array<{ yaml: string }>).map(version => version.yaml)).toEqual([yaml])
})

test('an incomplete task blocks the submit, not the way back from the YAML tab', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=none&name=incomplete`)
  await page.getByRole('button', { name: 'Command Task', exact: true }).click()
  await openLastTask(page)
  await page.locator('.cm-content').last().click()
  await page.keyboard.press('ControlOrMeta+A')
  await page.keyboard.press('Delete')
  await page.getByRole('tab', { name: 'YAML' }).click()
  await page.getByRole('tab', { name: 'Design' }).click()
  await expect(page.getByRole('tab', { name: 'Design' })).toHaveAttribute('aria-selected', 'true')
  await page.getByRole('button', { name: 'Submit', exact: true }).click()
  await expect(page.getByText('Task "task-1" needs a command.')).toBeVisible()
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await page.getByRole('tab', { name: 'YAML' }).click()
  await page.getByRole('button', { name: 'Submit', exact: true }).click()
  await expect(page.getByText('Task "task-1" needs a command.').first()).toBeVisible()
  await expect(page.getByRole('dialog')).toHaveCount(0)
})

test('the palette disables tasks the source cannot run and says why', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=none&name=commands-only`)
  await expect(page.getByRole('button', { name: 'Notebook Task', exact: true })).toBeDisabled()
  await expect(page.getByRole('button', { name: 'Python Task', exact: true })).toBeDisabled()
  await expect(page.getByRole('button', { name: 'Command Task', exact: true })).toBeEnabled()
  await expect(page.getByText(/this template has none/)).toBeVisible()
})

test('the task command is a shell line, run as typed', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=none&name=shell-line`)
  await page.getByRole('button', { name: 'Command Task', exact: true }).click()
  await openLastTask(page)
  await expect(page.getByText('File or folder', { exact: true })).toBeVisible()
  await replaceLastEditor(page, 'echo "hello command" | tr a-z A-Z')
  await page.getByRole('button', { name: 'Submit', exact: true }).click()
  await page.getByRole('button', { name: 'Submit Template' }).click()
  await page.waitForURL(new RegExp(`${uiBase}/pipelines\\?name=shell-line`))
  await page.getByRole('row', { name: /shell-line.*1 version/ }).getByRole('button', { name: 'Expand group' }).click()
  await page.getByRole('row', { name: /v1/ }).getByRole('button', { name: 'Run' }).click()
  await page.getByRole('button', { name: 'Start Run', exact: true }).click()
  await page.waitForURL(new RegExp(`${uiBase}/runs/[^/]+$`))
  await expect(page.getByText('HELLO COMMAND', { exact: true })).toBeVisible({ timeout: 30_000 })
})

test('an output typed in the editor is kept, and a later task gets it as an input', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=none&name=hand-over`)
  const rows = (label: string) => page.getByText(label, { exact: true }).locator('xpath=../..')
  await page.getByRole('button', { name: 'Command Task', exact: true }).click()
  await openLastTask(page)
  await replaceLastEditor(page, 'mkdir "$PIPER_OUTPUT_DIR/out" && echo weights-7 > "$PIPER_OUTPUT_DIR/out/w.txt"')
  await rows('Outputs').getByRole('button', { name: 'Add' }).click()
  await rows('Outputs').getByPlaceholder('name', { exact: true }).fill('weights')
  await rows('Outputs').getByPlaceholder('file or folder').fill('out')
  await page.getByRole('button', { name: 'Command Task', exact: true }).click()
  await openLastTask(page)
  await replaceLastEditor(page, 'cat "$PIPER_INPUT_DIR/got/w.txt"\necho \'{"accuracy": 0.91}\' > "$PIPER_OUTPUT_DIR/.metrics.json"')
  await expect(rows('Inputs').locator('datalist option')).toHaveCount(0)
  const nodes = page.locator('.react-flow__node')
  await nodes.first().locator('.react-flow__handle.source').dragTo(nodes.last().locator('.react-flow__handle.target'))
  await rows('Inputs').getByRole('button', { name: 'Add' }).click()
  await rows('Inputs').getByPlaceholder('name', { exact: true }).fill('got')
  await expect(rows('Inputs').locator('datalist option')).toHaveCount(1)
  await expect(rows('Inputs').locator('datalist option')).toHaveAttribute('value', 'task-1/weights')
  await rows('Inputs').getByPlaceholder('task/output').fill('task-1/weights')
  await page.getByRole('button', { name: 'Submit', exact: true }).click()
  await page.getByRole('button', { name: 'Submit Template' }).click()
  await page.waitForURL(new RegExp(`${uiBase}/pipelines\\?name=hand-over`))
  await page.getByRole('row', { name: /hand-over.*1 version/ }).getByRole('button', { name: 'Expand group' }).click()
  await page.getByRole('row', { name: /v1/ }).getByRole('button', { name: 'Run' }).click()
  await page.getByRole('button', { name: 'Start Run', exact: true }).click()
  await page.waitForURL(new RegExp(`${uiBase}/runs/[^/]+$`))
  await expect(page.getByTitle('task-2/accuracy').locator('xpath=../..')).toContainText('0.91', { timeout: 30_000 })
  await page.getByRole('button', { name: 'task-2', exact: true }).click()
  await expect(page.getByText('weights-7', { exact: true })).toBeVisible({ timeout: 30_000 })
})

test('a command task gets the volume folder picked for it', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=notebook-volume&volume=frontend-e2e-volume&name=volume-folder`)
  await page.getByRole('button', { name: 'Command Task', exact: true }).click()
  await openLastTask(page)
  await page.getByRole('button', { name: 'Browse Files in Volume' }).click()
  await page.getByRole('button', { name: 'support/', exact: false }).first().click()
  await replaceLastEditor(page, 'ls "$PIPER_SCRIPT_PATH"')
  await page.getByRole('button', { name: 'Submit', exact: true }).click()
  await page.getByRole('button', { name: 'Submit Template' }).click()
  await page.waitForURL(new RegExp(`${uiBase}/pipelines\\?name=volume-folder`))
  await page.getByRole('row', { name: /volume-folder.*1 version/ }).getByRole('button', { name: 'Expand group' }).click()
  await page.getByRole('row', { name: /v1/ }).getByRole('button', { name: 'Run' }).click()
  await page.getByRole('button', { name: 'Start Run', exact: true }).click()
  await page.waitForURL(new RegExp(`${uiBase}/runs/[^/]+$`))
  await expect(page.getByText('math_utils.py', { exact: true })).toBeVisible({ timeout: 30_000 })
})

test('a second run uses the environment that the first one prepared', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=notebook-volume&volume=frontend-e2e-volume&name=reuse-prepared`)
  await page.getByRole('button', { name: 'Python Task', exact: true }).click()
  await openLastTask(page)
  await page.locator('#task-source').fill('scripts/summarize.py')

  // The switch moves the .venv in the lines, both ways.
  const prepare = page.locator('.cm-content').first()
  const reuse = page.getByRole('checkbox', { name: 'Reuse the Prepared Environment' })
  await expect(reuse).toBeChecked()
  await expect(prepare).toHaveText('python3 -m venv "$PIPER_PREPARED_DIR"/.venv')
  await reuse.click()
  await expect(prepare).toHaveText('python3 -m venv .venv')
  await reuse.click()
  await expect(prepare).toHaveText('python3 -m venv "$PIPER_PREPARED_DIR"/.venv')

  await replaceLastEditor(page, '"$PIPER_PREPARED_DIR"/.venv/bin/python -c "print(6 * 7)"')
  await page.getByRole('button', { name: 'Submit', exact: true }).click()
  await page.getByRole('button', { name: 'Submit Template' }).click()
  await page.waitForURL(new RegExp(`${uiBase}/pipelines\\?name=reuse-prepared`))

  const response = await page.request.get(`${backend}${projectBase}/pipeline-templates?name=reuse-prepared`)
  const [template] = await response.json() as Array<{ id: string }>
  for (const skipped of [false, true]) {
    const started = await page.request.post(`${backend}${projectBase}/pipeline-templates/${template.id}/run`, { data: {} })
    expect(started.ok()).toBeTruthy()
    const { run_id: runID } = await started.json() as { run_id: string }
    await page.goto(`${uiBase}/runs/${runID}`)
    await expect(page.getByText('42', { exact: true })).toBeVisible({ timeout: 30_000 })
    await expect(page.getByText(/prepare skipped/)).toHaveCount(skipped ? 1 : 0)
  }
})

test("a notebook task's parameters are read from the notebook, without replacing a typed value", async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=notebook-volume&volume=frontend-e2e-volume&name=notebook-params`)
  await page.getByRole('button', { name: 'Notebook Task', exact: true }).click()
  await openLastTask(page)
  const read = page.getByRole('button', { name: 'Read From Notebook' })
  await expect(read).toBeDisabled()
  await page.locator('#task-source').fill('notebooks/missing.ipynb')
  await read.click()
  await expect(page.getByText('notebook not found in the volume')).toBeVisible()

  await page.locator('#task-source').fill('notebooks/build_features.ipynb')
  await read.click()
  await expect(page.getByText('No cell of this notebook has the tag "parameters".')).toBeVisible()

  await page.locator('#task-source').fill('notebooks/parameters.ipynb')
  await read.click()
  await expect(page.getByText('Added 2 of the 3 parameters in the notebook. Not a plain number, boolean or text: layers.')).toBeVisible()
  const value = page.getByPlaceholder('value', { exact: true }).first()
  await expect(page.getByPlaceholder('name', { exact: true }).first()).toHaveValue('multiplier')
  await expect(value).toHaveValue('2')

  await value.fill('7')
  await read.click()
  await expect(page.getByText('Added 0 of the 3 parameters in the notebook. Those already here kept their values.')).toBeVisible()
  await expect(value).toHaveValue('7')
})

test('a run is started with other parameter values, and only those are its own', async ({ page }) => {
  const created = await page.request.post(`${backend}${projectBase}/pipeline-templates`, { data: { yaml: `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: run-params
spec:
  steps:
    - name: fit
      run:
        command: ["sh", "-c", "echo lr=$PIPER_PARAM_lr mode=$PIPER_PARAM_mode"]
      params:
        lr: 0.1
        mode: fast
` } })
  expect(created.ok(), await created.text()).toBeTruthy()

  await page.goto(`${uiBase}/pipelines?name=run-params`)
  await page.getByRole('button', { name: /run-params.*1 version/ }).click()
  await page.getByRole('row', { name: /v1/ }).getByRole('button', { name: 'Run' }).click()
  await expect(page.getByLabel('mode', { exact: true })).toHaveAttribute('placeholder', 'fast')
  await page.getByLabel('lr', { exact: true }).fill('0.5')
  const request = page.waitForRequest(req => req.method() === 'POST' && req.url().endsWith('/run'))
  await page.getByRole('button', { name: 'Start Run', exact: true }).click()
  expect((await request).postDataJSON()).toEqual({ params: { lr: 0.5 } })

  await page.waitForURL(new RegExp(`${uiBase}/runs/[^/]+$`))
  await expect(page.getByText('lr=0.5 mode=fast', { exact: true })).toBeVisible({ timeout: 30_000 })
  const own = page.locator('dl').filter({ has: page.getByText('lr', { exact: true }) })
  await expect(own).toContainText('0.5')
  await expect(own).not.toContainText('mode')
})

test('declared parameters are described, chosen from a list, and refused before a run starts', async ({ page }) => {
  const yaml = `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: declared-params
spec:
  parameters:
    lr: {description: Step size., type: number, min: 0, max: 1}
    mode: {type: string, choices: [fast, "3"]}
  steps:
    - name: fit
      run:
        command: ["sh", "-c", "echo lr=$PIPER_PARAM_lr mode=$PIPER_PARAM_mode"]
      params: {lr: 0.1, mode: fast}
`
  const created = await page.request.post(`${backend}${projectBase}/pipeline-templates`, { data: { yaml } })
  expect(created.ok(), await created.text()).toBeTruthy()

  // A run: the server's refusal stays in the dialog, and a chosen value keeps its type.
  await page.goto(`${uiBase}/pipelines?name=declared-params`)
  await page.getByRole('button', { name: /declared-params.*1 version/ }).click()
  await page.getByRole('row', { name: /v1/ }).getByRole('button', { name: 'Run' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByText('Step size. Takes number, 0 to 1.')).toBeVisible()
  await dialog.getByLabel('lr', { exact: true }).fill('5')
  await dialog.getByRole('combobox', { name: 'mode' }).click()
  await page.getByRole('option', { name: '3', exact: true }).click()
  await dialog.getByRole('button', { name: 'Start Run', exact: true }).click()
  await expect(dialog.getByText('parameters: lr must be at most 1, got 5')).toBeVisible()
  await dialog.getByLabel('lr', { exact: true }).fill('0.5')
  const request = page.waitForRequest(req => req.method() === 'POST' && req.url().endsWith('/run'))
  await dialog.getByRole('button', { name: 'Start Run', exact: true }).click()
  expect((await request).postDataJSON()).toEqual({ params: { lr: 0.5, mode: '3' } })
  await page.waitForURL(new RegExp(`${uiBase}/runs/[^/]+$`))
  await expect(page.getByText('lr=0.5 mode=3', { exact: true })).toBeVisible({ timeout: 30_000 })

  // A sweep with one wrong run starts none.
  await page.goto(`${uiBase}/experiments/new`)
  await page.locator('#experiment-name').fill('declared-sweep')
  await page.locator('#sweep-pipeline').click()
  await page.getByRole('option', { name: 'declared-params v1' }).click()
  await page.getByRole('tab', { name: 'Value Lists' }).click()
  await expect(page.getByText('Takes one of fast, 3.')).toBeVisible()
  await page.getByLabel('Values of lr').fill('0.2, 2')
  await page.getByRole('button', { name: 'Fill Table' }).click()
  await page.getByRole('button', { name: 'Create Sweep' }).click()
  await expect(page.getByText('parameters: run 2: lr must be at most 1, got 2')).toBeVisible()
  const runs = await page.request.get(`${backend}${projectBase}/runs?experiment=declared-sweep`)
  expect(await runs.json()).toEqual([])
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

test('a name another task has is refused in the field, and a rename keeps the dependency', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=none&name=renamed`)
  await page.getByRole('tab', { name: 'YAML' }).click()
  await replaceYaml(page, `apiVersion: piper/v1
kind: Pipeline
metadata:
  name: renamed
spec:
  steps:
    - name: prep
      run:
        command: [echo, prep]
    - name: fit
      depends_on: [prep]
      run:
        command: [echo, fit]
`)
  await page.getByRole('tab', { name: 'Design' }).click()
  const edges = page.locator('.react-flow__edge')
  await expect(edges).toHaveCount(1)
  const taskName = page.getByRole('textbox', { name: 'Task Name' })
  await expect(async () => {
    await page.locator('.react-flow__node').first().click()
    await expect(taskName).toHaveValue('prep', { timeout: 1000 })
  }).toPass()

  await taskName.fill('fit')
  await taskName.blur()
  await expect(page.getByText('Another task is named "fit".')).toBeVisible()
  await expect(taskName).toHaveValue('prep')

  await taskName.fill('')
  await taskName.pressSequentially('fitures')
  await taskName.press('Enter')
  await expect(edges).toHaveCount(1)
  await page.getByRole('tab', { name: 'YAML' }).click()
  await expect(page.locator('.cm-content').first()).toContainText('depends_on: ["fitures"]')
})

test('a task dragged from the palette is added only where the canvas takes it', async ({ page }) => {
  await page.goto(`${uiBase}/pipelines/editor?source=none&name=drag-drop`)
  const palette = page.getByRole('button', { name: 'Command Task' })
  const nodes = page.locator('.react-flow__node')
  await palette.click()
  await expect(nodes).toHaveCount(1)
  await openLastTask(page)
  await replaceLastEditor(page, 'echo intact')
  const command = page.locator('.cm-content').last()

  // On an editor of the open task, and on a part of the page that takes nothing.
  await palette.dragTo(command)
  await palette.dragTo(page.getByText('Source Workspace', { exact: false }).last())
  await expect(command).toHaveText('echo intact')
  await expect(nodes).toHaveCount(1)

  await palette.dragTo(page.locator('.react-flow__pane'), { targetPosition: { x: 40, y: 40 } })
  await expect(nodes).toHaveCount(2)
})
