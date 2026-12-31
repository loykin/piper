import { describe, expect, it } from 'vitest'
import { designable, draftFromYaml, editDraft, type TemplateDraft } from './draft'
import { buildPipelineDraftYaml, type PipelineStepDraft } from './editor'
import { draftProblems, renameStep, taskNameProblem } from './editorModel'

const TEXT = `# nightly training
kind: Pipeline
apiVersion: piper/v1
metadata:
  name: train # shown in the list
spec:
  steps:
    - name: prep
      run:
        command: ['echo', 'prep']
    - name: fit
      depends_on: [prep]
      run:
        command: [python, fit.py]
      params:
        lr: 0.10 # tuned by hand
`

function open(yaml: string): TemplateDraft {
  const draft = draftFromYaml(yaml, undefined)
  expect([draft.yaml, draft.parseError, draft.difference]).toEqual([yaml, '', null])
  return draft
}

const withParams = (...params: [string, string][]) => {
  const draft = open(TEXT)
  const steps = draft.design.steps.map((step, i) => i === 1 ? { ...step, params: params.map(([key, value]) => ({ key, value })) } : step)
  return editDraft(draft, { ...draft.design, steps })
}
const withoutIds = (steps: PipelineStepDraft[]) => steps.map(step => ({ ...step, id: '' }))

describe('a draft', () => {
  it('keeps the text as opened until a Design edit, which writes all of it', () => {
    const draft = open(TEXT)
    expect(draft.reformats).toBe(true)
    expect(editDraft(draft, draft.design).yaml).toBe(TEXT)
    const edited = editDraft(draft, { ...draft.design, name: 'retrain' })
    expect(edited.yaml).toBe(buildPipelineDraftYaml(edited.design))
    const reopened = open(edited.yaml)
    expect(reopened.reformats).toBe(false)
    expect(reopened.design.name).toBe('retrain')
    expect(withoutIds(reopened.design.steps)).toEqual(withoutIds(edited.design.steps))
  })

  it('keeps declared metrics, in their order, through a Design edit', () => {
    const metrics = [{ name: 'recall', label: '재현율: 전체', unit: '%', goal: 'highest' }, { name: 'fit/loss' }]
    const draft = open(TEXT.replace('  steps:', `  metrics: ${JSON.stringify(metrics)}\n  steps:`))
    const edited = editDraft(draft, { ...draft.design, name: 'retrain' })
    expect(open(edited.yaml).design.metrics).toEqual(metrics)
  })

  it('keeps declared parameters through a Design edit', () => {
    const declared = 'parameters: {lr: {description: "Step size: small, first", type: number, min: 1.0e-3}, on: {choices: ["yes", 3]}}'
    const draft = open(TEXT.replace('  steps:', `  ${declared}\n  steps:`))
    const edited = editDraft(draft, { ...draft.design, name: 'retrain' })
    expect(open(edited.yaml).design.parameters).toEqual({
      lr: { description: 'Step size: small, first', type: 'number', min: 0.001 }, on: { choices: ['yes', 3] } })
  })

  it('keeps the last readable model while the text does not parse', () => {
    const { design } = open(TEXT)
    const draft = draftFromYaml('spec: [', undefined, design)
    expect([draft.parseError === '', draft.design === design, designable(draft)]).toEqual([false, true, false])
  })
})

describe('what Design can open', () => {
  it('opens an incomplete task, which only blocks submit', () => {
    const draft = open(TEXT.replace("command: ['echo', 'prep']", 'path: prep.py'))
    expect(draftProblems(draft.design, '')).toEqual(['Task "prep" needs a command.'])
  })

  it('refuses a version the author wrote, a prepare line of several lines, and a value the server types differently', () => {
    expect(draftFromYaml(TEXT.replace('\nspec', '\n  version: 3\nspec'), undefined).difference).toBe('metadata.version')
    expect(draftFromYaml(TEXT.replace('fit.py]', 'fit.py]\n        prepare: [[sh, -c, "a\\nb"]]'), undefined).difference).toMatch(/^spec\.steps\[1\]\.run\.prepare/)
    for (const value of ['0777', '1_000', '2026-12-22', 'null', '"120"']) {
      expect(draftFromYaml(TEXT.replace('0.10', value), undefined).difference, value).toBe('spec.steps[1].params.lr')
    }
  })
})

describe('parameters', () => {
  it('are written as any key and any text, and read back the same', () => {
    const strings = ['*.csv', '&a', '[1', 'a: b', '# c', '0777', '1_000', '2026-12-22', 'null', '', ' x ', 'a\nb', "it's \"q\""]
    const params = [...strings, '120', '-1.5e-4', 'true'].map((text): [string, string] => [text || 'empty', text])
    const { yaml } = withParams(...params)
    expect(yaml).toContain('"*.csv": "*.csv"\n')
    expect(yaml).toContain('"-1.5e-4": -1.5e-4\n')
    const read = open(yaml).design.steps[1].params
    expect(Object.fromEntries(read.map(({ key, value }) => [key, value]))).toEqual({
      ...Object.fromEntries(params.map(([key, value]) => [key.trim(), value])), '-1.5e-4': '-0.00015',
    })
  })

  it('keep their names through a Design edit, also ones YAML reads as something else', () => {
    const draft = open(TEXT.replace('lr: 0.10', '007: a\n        1.0: b\n        TRUE: c'))
    const { yaml } = editDraft(draft, { ...draft.design, name: 'retrain' })
    expect(open(yaml).design.steps[1].params.map(param => param.key).sort()).toEqual(['007', '1.0', 'TRUE'])
    expect(yaml).toContain('"007": "a"\n')
  })

  it('that are no string are a reason, not a crash', () => {
    expect(draftFromYaml(TEXT.replace('lr: 0.10', '? [a]\n        : 1'), undefined).parseError).toMatch(/keys must be strings/)
  })

  it('with the same name keep both rows, and block submit', () => {
    const draft = withParams(['lr', '1'], ['lr', '2'])
    expect(draft.design.steps[1].params).toHaveLength(2)
    expect(draftProblems(draft.design, '')).toEqual(['Task "fit" has two parameters named "lr".'])
  })
})

describe('a script', () => {
  const written = (script: string) => {
    const draft = open(TEXT)
    const steps = draft.design.steps.map((step, i) => i === 0 ? { ...step, command: ['sh', '-ec', script] } : step)
    const { yaml } = editDraft(draft, { ...draft.design, steps })
    expect(open(yaml).design.steps[0].command[2]).toBe(script)
    return yaml
  }

  it('is written line by line', () => {
    expect(written("cat <<'X'\n  a: \"b\"\n\nX")).toContain(`          - |-
            cat <<'X'
              a: "b"

            X
`)
  })

  it('that starts with a tab stays quoted, as the server reads no such block', () => {
    expect(written('\techo a\necho b')).toContain('- "\\techo a\\necho b"')
  })
})

describe('inputs and outputs', () => {
  it('have only the fields the server uses, and another one keeps the text out of Design', () => {
    const io = `${TEXT}      inputs:\n        - {name: raw, from: prep/raw}\n      outputs:\n        - {name: model, path: out}\n`
    expect(open(io).design.steps[1]).toMatchObject({ inputs: [{ name: 'raw', from: 'prep/raw' }], outputs: [{ name: 'model', path: 'out' }] })
    expect(draftFromYaml(io.replace('from: prep/raw', 'from: prep/raw, path: x'), undefined).difference).toBe('spec.steps[1].inputs[0].path')
  })
})

describe('renaming a task', () => {
  it('takes what refers to it along and refuses a name in use', () => {
    const { steps } = open(`${TEXT}      inputs:\n        - {name: raw, from: prep/raw}\n`).design
    expect(taskNameProblem(steps, 0, 'fit ')).toBe('Another task is named "fit".')
    expect(taskNameProblem(steps, 0, ' ')).toBe('Task name is required.')
    expect(taskNameProblem(steps, 0, 'fits')).toBe('')
    expect(renameStep(steps, 0, 'fits ').map(step => [step.name, step.dependsOn])).toEqual([['fits', []], ['fit', ['fits']]])
    expect(renameStep(steps, 0, 'fits')[1].inputs[0].from).toBe('fits/raw')
  })

  it('leaves dependencies alone while another task still has the old name', () => {
    const { steps } = open(TEXT).design
    const added = { ...steps[1], id: 'new', name: 'prep', dependsOn: [] }
    expect(renameStep([...steps, added], 2, 'extra')[1].dependsOn).toEqual(['prep'])
  })
})
