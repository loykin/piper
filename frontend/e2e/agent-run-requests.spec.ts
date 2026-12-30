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
    const { result } = await response.json() as { result: { isError?: boolean, content: { text: string }[], structuredContent: { id: string, status: string, run_ids: string[] } } }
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
  await page.getByRole('button', { name: 'Pipeline Runs', exact: true }).click()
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
