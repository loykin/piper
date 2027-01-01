import { expect, test } from '@playwright/test'

const api = 'http://127.0.0.1:18080/api/projects/e2e'
const seed = '1760000000000000123'

test('an integer over 2^53 reaches the step and the page digit for digit', async ({ page, request }) => {
  const name = `exact-${Date.now()}`
  const created = await request.post(`${api}/pipeline-templates`, { data: { yaml: `apiVersion: piper/v1
kind: Pipeline
metadata: {name: ${name}}
spec:
  steps:
    - name: show
      params: {seed: 9007199254740993}
      run: {command: [sh, -c, 'echo "env=$PIPER_PARAM_seed"; cat "$PIPER_PARAMS_FILE"']}
` } })
  const { id } = await created.json() as { id: string }

  // Entered in the form, whose default is exact too.
  await page.goto(`/ui/projects/e2e/pipelines?name=${name}`)
  await page.getByRole('button', { name: 'Run', exact: true }).first().click()
  const dialog = page.getByRole('dialog')
  const field = dialog.getByLabel('seed')
  await expect(field).toHaveAttribute('placeholder', /9007199254740993/)
  await field.fill(seed)
  const sent = page.waitForRequest(request => request.method() === 'POST' && request.url().endsWith(`/pipeline-templates/${id}/run`))
  await dialog.getByRole('button', { name: /^(Run|Start)/ }).click()
  expect((await sent).postData()).toContain(`"seed":${seed}`)

  const runs = async () => (await (await request.get(`${api}/runs?pipeline_name=${name}`)).json()) as { id: string; status: string }[]
  await expect.poll(async () => (await runs())[0]?.status, { timeout: 30_000 }).toBe('success')
  const [run] = await runs()
  const logs = await (await request.get(`${api}/runs/${run.id}/steps/show/logs`)).text()
  expect(logs).toContain(`env=${seed}`)
  expect(logs).toContain(`seed: ${seed}`)
  await page.goto(`/ui/projects/e2e/runs/${run.id}`)
  await expect(page.getByText(seed).first()).toBeVisible()
})
