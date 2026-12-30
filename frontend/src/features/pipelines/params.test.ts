import { describe, expect, it } from 'vitest'
import { paramChoices, paramHint, runParams, templateParams } from './params'

describe('templateParams', () => {
  it('lists each name once, with every value the tasks give it', () => {
    expect(templateParams(`spec:
  steps:
    - name: prep
    - name: fit
      params: {lr: 0.1, epochs: 5, layers: [8, 4]}
    - name: eval
      params: {lr: 0.2, epochs: 5, mode: fast}
`)).toEqual([
      { name: 'lr', values: ['0.1', '0.2'], isText: false },
      { name: 'epochs', values: ['5'], isText: false },
      { name: 'layers', values: ['[8,4]'], isText: false },
      { name: 'mode', values: ['fast'], isText: true },
    ])
  })
})

describe('values of more than one type', () => {
  it('keep a text apart from the number it looks like', () => {
    expect(templateParams(`spec:
  steps:
    - params: {size: 3, mode: "", tag: ""}
    - params: {size: "3", mode: fast, tag: 1}
`)).toEqual([
      { name: 'size', values: ['3', '"3"'], isText: false },
      { name: 'mode', values: ['""', 'fast'], isText: true },
      { name: 'tag', values: ['""', '1'], isText: false },
    ])
  })
})

describe('runParams', () => {
  it('sends only what was entered, in the type the template gives the parameter', () => {
    const params = templateParams(`spec:
  steps:
    - params: {lr: 0.1, epochs: 5, shuffle: true, layers: [8, 4], flag: "true", version: "3", device: 0}
`)
    expect(runParams(params, {
      lr: '0.5', epochs: '', shuffle: 'false', layers: '[16, 8]', flag: 'false', version: '4', device: 'cpu',
    })).toEqual({ lr: 0.5, shuffle: false, layers: [16, 8], flag: 'false', version: '4', device: 'cpu' })
  })
})

describe('declared parameters', () => {
  const params = templateParams(`spec:
  parameters:
    lr: {description: Step size., type: number, min: 0, max: 1}
    opt: {type: string, choices: [adam, "3"]}
    shuffle: {type: boolean}
    seed: {type: integer, min: 0}
    note:
  steps:
    - params: {plain: 1, lr: 0.1, opt: adam}
`)

  it('come first, also without a value in a task', () => {
    expect(params.map(({ name, values, isText }) => [name, values, isText])).toEqual([
      ['lr', ['0.1'], false], ['opt', ['adam'], true], ['shuffle', [], false], ['seed', [], false], ['note', [], false], ['plain', ['1'], false]])
    expect(params.at(-1)!.declared).toBeUndefined()
  })

  it('say what they take', () => {
    expect(params.map(param => paramHint(param, false))).toEqual([
      'Step size. Takes number, 0 to 1.', 'Takes one of adam, 3.', 'Takes one of true, false.', 'Takes integer, at least 0.', '', ''])
    expect(paramHint(params[1], true)).toBe('')
  })

  it('offer choices that are sent in their own type', () => {
    expect(paramChoices(params[1])).toEqual(['adam', '3'])
    expect(runParams(params, { opt: '3', shuffle: 'false' })).toEqual({ opt: '3', shuffle: false })
  })
})
