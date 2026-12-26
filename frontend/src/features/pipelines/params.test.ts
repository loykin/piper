import { describe, expect, it } from 'vitest'
import { runParams, templateParams } from './params'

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
