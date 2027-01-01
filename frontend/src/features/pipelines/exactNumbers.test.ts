import { expect, it } from 'vitest'
import { findPipelineDraftYamlDifference, parsePipelineDraftYaml, buildPipelineDraftYaml } from './editor'
import { notebookParams } from './notebookParams'
import { runParams, templateParams } from './params'
import { combinations, listValues, newTrials, trialsFromJson, trialsFromRuns } from './trials'
import { parameterCell } from '@/features/runs/comparison'
import { parseParams } from '@/features/runs/params'
import { parseExactJSON } from '@/lib/exactNumbers'

const seed = '1760000000000000123'
const yaml = `apiVersion: piper/v1
kind: Pipeline
metadata: {name: p}
spec:
  parameters: {seed: {type: integer, min: 9007199254740993, choices: [${seed}, 1760000000000000124]}}
  steps:
    - name: fit
      run: {command: [a]}
      params: {seed: ${seed}, lr: 1.5, epochs: 3}
`

it('an integer over 2^53 keeps its digits on every way from a form to the server', () => {
  const params = templateParams(yaml)
  expect(params.map(({ name, values }) => [name, values])).toEqual([['seed', [seed]], ['lr', ['1.5']], ['epochs', ['3']]])
  expect(JSON.stringify(runParams(params, { seed, lr: '2', epochs: '[9007199254740993]' }))).toBe(`{"seed":${seed},"lr":2,"epochs":[9007199254740993]}`)
  const values = listValues(`${seed}, 1760000000000000124`, false)
  const sweep = trialsFromRuns(combinations([{ param: params[0], values }]))
  expect(sweep.json).toContain(`{"seed": ${seed}}`)
  const read = trialsFromJson(sweep.json, newTrials(), params)
  expect(read.runs.map(run => run.params.seed.text)).toEqual([seed, '1760000000000000124'])
  expect(notebookParams([`seed = 1_760_000_000_000_000_123`]).params).toEqual([{ key: 'seed', value: seed }])
})

it('the visual editor writes it back as it was', () => {
  const draft = parsePipelineDraftYaml(yaml)
  const written = buildPipelineDraftYaml(draft)
  for (const text of [`"seed": ${seed}`, 'min: 9007199254740993', '1760000000000000124']) expect(written).toContain(text)
  expect(findPipelineDraftYamlDifference(yaml, draft)).toBeNull()
  expect(findPipelineDraftYamlDifference(yaml.replace(/0123, lr/, '0125, lr'), draft)).not.toBeNull()
})

it('runs are told apart by it, and other numbers stay numbers', () => {
  const run = (value: string) => parseExactJSON(`{"step_inputs": {"fit": {"defaults": {"seed": ${seed}}, "effective": {"seed": ${value}, "lr": 1e20, "epochs": 3}}}}`) as Parameters<typeof parameterCell>[0]
  expect(parameterCell(run(seed), { step: 'fit', key: 'seed' })).toEqual({ text: seed, original: seed, changed: false })
  expect(parameterCell(run('1760000000000000124'), { step: 'fit', key: 'seed' }).changed).toBe(true)
  expect(run(seed).step_inputs!.fit.effective).toMatchObject({ lr: 1e20, epochs: 3 })
  expect(parseParams(`{"seed": ${seed}}`)).toEqual({ seed })
})
