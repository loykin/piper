import { expect, test, type APIRequestContext } from '@playwright/test'

// An agent asks for runs over the real MCP endpoint and an admin decides in the UI.

const api = '/api/projects/e2e'

/** An MCP session of an agent; the answer of a tool call, or the text of its refusal. */
async function connect(request: APIRequestContext) {
  const opened = await request.post(`${api}/mcp`, { data: {
    jsonrpc: '2.0', id: 1, method: 'initialize',
    params: { protocolVersion: '2025-11-25', capabilities: {}, clientInfo: { name: 'e2e-agent' } },
  } })
  const headers = { 'Mcp-Session-Id': opened.headers()['mcp-session-id'], 'MCP-Protocol-Version': '2025-11-25' }
  return async (name: string, args: object) => {
    const response = await request.post(`${api}/mcp`, { headers, data: { jsonrpc: '2.0', id: 2, method: 'tools/call', params: { name, arguments: args } } })
    const { result } = await response.json() as { result: { isError?: boolean, content: { text: string }[], structuredContent: { id: string, status: string, run_ids: string[], text: string, matches: number, total_lines: number, lines: { line: number, text: string }[], files: { path: string }[] } } }
    return { ...result.structuredContent, refusal: result.isError ? result.content[0].text : '' }
  }
}

test('runs an agent asks for start when an admin approves them, and none when denied', async ({ page, request }) => {
  const name = `agent-${Date.now()}`
  const created = await request.post(`${api}/pipeline-templates`, { data: { yaml: `apiVersion: piper/v1
kind: Pipeline
metadata: {name: ${name}}
spec:
  parameters:
    lr: {type: number, max: 1}
  steps:
    - name: fit
      run: {command: ["sh", "-c", "echo lr=$PIPER_PARAM_lr"]}
      params: {lr: 0.1}
` } })
  const { id: version } = await created.json() as { id: string }
  const agent = await connect(request)

  const wrong = await agent('piper_start_runs', { template_version_id: version, runs: [{ params: { lr: 5 } }] })
  expect(wrong.refusal).toContain('lr must be at most 1')

  const runs = [{ name: 'low', params: { lr: 0.2 } }, { params: { lr: 0.4 } }]
  const asked = await agent('piper_start_runs', { template_version_id: version, experiment: name, runs })
  expect(asked.status).toBe('awaiting_approval')

  await page.goto('/ui/projects/e2e/agents')
  // The page opens on the other tab, so this one says that something waits.
  await page.getByRole('button', { name: /^Pipeline Runs \(\d+ Waiting\)$/ }).click()
  await page.getByRole('row', { name: new RegExp(`${name} v1`) }).click()
  const panel = page.locator('.side-panel-panel')
  await expect(panel.getByText('lr = 0.2')).toBeVisible()
  await expect(panel.getByText('e2e-agent')).toBeVisible()
  await panel.getByRole('button', { name: 'Approve', exact: true }).click()
  await expect(panel.getByRole('link', { name: 'Open Run' })).toHaveCount(2)
  await expect(panel.getByRole('button', { name: 'Approve', exact: true })).toHaveCount(0)

  const started = await agent('piper_get_run_request', { id: asked.id })
  expect(started.status).toBe('started')
  await panel.getByRole('link', { name: 'Open Run' }).first().click()
  await expect(page).toHaveURL(new RegExp(`/runs/${started.run_ids[0]}$`))
  await expect(page.getByText('lr=0.2', { exact: true })).toBeVisible({ timeout: 30_000 })

  const second = await agent('piper_start_runs', { template_version_id: version, experiment: name, runs: [{ params: {} }] })
  await page.goto('/ui/projects/e2e/agents?tab=runs')
  await page.getByRole('row', { name: new RegExp(`${name} v1.*Awaiting`, 'i') }).click()
  await expect(panel.getByText('Template values')).toBeVisible()
  await panel.getByRole('button', { name: 'Deny', exact: true }).click()
  await expect(panel.getByRole('button', { name: 'Deny', exact: true })).toHaveCount(0)
  expect(await agent('piper_get_run_request', { id: second.id })).toMatchObject({ status: 'denied', run_ids: [] })
})

test('a request with a parameter the pipeline does not have says so before it is approved', async ({ page, request }) => {
  const name = `agent-typo-${Date.now()}`
  const created = await request.post(`${api}/pipeline-templates`, { data: { yaml: `apiVersion: piper/v1
kind: Pipeline
metadata: {name: ${name}}
spec:
  steps:
    - name: fit
      run: {command: ["true"]}
      params: {lr: 0.1}
` } })
  const { id: version } = await created.json() as { id: string }
  const agent = await connect(request)
  await agent('piper_start_runs', { template_version_id: version, runs: [{ params: { lr: 0.2, learning_rate: 0.3 } }] })
  await page.goto('/ui/projects/e2e/agents?tab=runs')
  await page.getByRole('row', { name: new RegExp(`${name} v1`) }).click()
  const panel = page.locator('.side-panel-panel')
  await expect(panel.getByText('Not a parameter of this pipeline: learning_rate.')).toBeVisible()
  await panel.getByRole('button', { name: 'Deny', exact: true }).click()
  await expect(panel.getByRole('button', { name: 'Deny', exact: true })).toHaveCount(0)
})

test('an agent reads why a run failed and what it kept, until an admin turns artifact contents off', async ({ page, request }) => {
  const started = await request.post(`${api}/runs`, { data: { yaml: `apiVersion: piper/v1
kind: Pipeline
metadata: {name: agent-debug}
spec:
  steps:
    - name: prep
      run: {command: ["sh", "-c", "mkdir $PIPER_OUTPUT_DIR/out; echo '{\\"rows\\":7}' > $PIPER_OUTPUT_DIR/out/stats.json"]}
      outputs: [{name: out, path: out}]
    - name: fit
      depends_on: [prep]
      run: {command: ["sh", "-c", "echo 'Warning: only 7 rows'; seq 1 300; echo 'ValueError: nan'; exit 1"]}
` } })
  const { run_id: runID } = await started.json() as { run_id: string }
  await expect.poll(async () => (await (await request.get(`${api}/runs/${runID}`)).json() as { run: { status: string } }).run.status, { timeout: 30_000 }).toBe('failed')

  const agent = await connect(request)
  const end = await agent('piper_read_step_log', { run_id: runID, step: 'fit', max_lines: 50 })
  expect(end.lines).toHaveLength(50)
  expect(end.lines.some(l => l.text === 'ValueError: nan')).toBe(true)
  const found = await agent('piper_read_step_log', { run_id: runID, step: 'fit', search: '^(warning|valueerror)' })
  expect(found.lines.map(l => l.text)).toEqual(['Warning: only 7 rows', 'ValueError: nan'])

  const path = 'prep/out/stats.json'
  expect((await agent('piper_list_run_artifacts', { run_id: runID })).files.map(f => f.path)).toEqual([path])
  expect((await agent('piper_read_run_artifact', { run_id: runID, path })).text).toBe('{"rows":7}\n')

  await page.goto('/ui/projects/e2e/agents?tab=runs')
  const contents = page.getByRole('switch', { name: 'Agents Read Artifact Contents' })
  await expect(contents).toBeChecked()
  await contents.click()
  await expect(contents).not.toBeChecked()
  await expect(page.getByRole('combobox', { name: 'Execution Policy' })).toContainText('Approval Required')
  expect((await agent('piper_read_run_artifact', { run_id: runID, path })).refusal).toContain('turned off')
  expect((await agent('piper_list_run_artifacts', { run_id: runID })).files).toHaveLength(1)
  await contents.click()
  await expect(contents).toBeChecked()
  expect((await agent('piper_read_run_artifact', { run_id: runID, path })).text).toContain('rows')
})

test('a pipeline an agent wrote is compared with the last a person saved, and only an admin lets it run', async ({ page, request }) => {
  const name = `agent-wrote-${Date.now()}`
  const yaml = (command: string, lr = 0.1) => `apiVersion: piper/v1
kind: Pipeline
metadata: {name: ${name}}
spec:
  steps:
    - name: fit
      run: {command: ["sh", "-c", "${command}"]}
      params: {lr: ${lr}}
`
  await request.post(`${api}/pipeline-templates`, { data: { yaml: yaml('echo by a person') } })
  const agent = await connect(request)
  expect((await agent('piper_save_pipeline_template', { yaml: yaml('echo x').replace('command', 'comand') })).refusal).toContain('comand')
  // The second changes only a parameter of the first, which nobody has read.
  await agent('piper_save_pipeline_template', { yaml: yaml('echo by an agent') })
  const { id: version } = await agent('piper_save_pipeline_template', { yaml: yaml('echo by an agent', 0.2) })
  const asked = await agent('piper_start_runs', { template_version_id: version, runs: [{ params: { rate: 1 } }] })
  expect(asked).toMatchObject({ status: 'awaiting_approval', unchecked_params: ['rate'] })

  await page.goto('/ui/projects/e2e/agents?tab=runs')
  await page.getByRole('row', { name: new RegExp(`${name} v3`) }).click()
  const panel = page.locator('.side-panel-panel')
  const notice = panel.getByRole('note', { name: 'Saved by an Agent' })
  await expect(notice).toContainText('The agent e2e-agent saved this version.')
  await expect(notice).toContainText('Compared with v1, the last version a person saved.')
  await expect(notice).toContainText('fit: run.command')
  await expect(notice).toContainText('+ ["sh","-c","echo by an agent"]')
  const written = panel.getByLabel('Pipeline YAML', { exact: true })
  await expect(written).toContainText('-       params: {lr: 0.1}')
  await expect(written).toContainText('+       params: {lr: 0.2}')
  await expect(written).toContainText('kind: Pipeline')
  await panel.getByRole('button', { name: 'Approve', exact: true }).click()
  await expect(panel.getByRole('link', { name: 'Open Run' })).toHaveCount(1)

  await page.goto(`/ui/projects/e2e/pipelines?name=${name}`)
  await page.getByRole('row', { name: new RegExp(name) }).first().getByRole('button', { name: 'Expand detail row' }).click()
  await page.getByRole('row', { name: /^v3/ }).getByText('Agent', { exact: true }).click()
  await expect(panel.getByText('Agent e2e-agent', { exact: false }).first()).toBeVisible()
  await expect(page.getByRole('row', { name: /^v1/ }).getByText('Agent', { exact: true })).toHaveCount(0)
})

test('the instructions name only tools the server has', async ({ request }) => {
  const opened = await request.post(`${api}/mcp`, { data: {
    jsonrpc: '2.0', id: 1, method: 'initialize', params: { protocolVersion: '2025-11-25', capabilities: {}, clientInfo: { name: 'e2e-agent' } },
  } })
  const { result: { instructions } } = await opened.json() as { result: { instructions: string } }
  const listed = await request.post(`${api}/mcp`, {
    headers: { 'Mcp-Session-Id': opened.headers()['mcp-session-id'], 'MCP-Protocol-Version': '2025-11-25' },
    data: { jsonrpc: '2.0', id: 2, method: 'tools/list' },
  })
  const { result: { tools } } = await listed.json() as { result: { tools: { name: string }[] } }
  const named = [...new Set(instructions.match(/piper_[a-z_]+/g))]
  expect(named.length).toBeGreaterThan(10)
  expect(tools.filter(tool => /approve|deny|delete|deploy/.test(tool.name))).toEqual([])
  expect(named.filter(name => !tools.some(tool => tool.name === name))).toEqual([])
})
