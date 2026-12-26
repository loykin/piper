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
      { name: 'lr', values: ['0.1', '0.2'] },
      { name: 'epochs', values: ['5'] },
      { name: 'layers', values: ['[8,4]'] },
      { name: 'mode', values: ['fast'] },
    ])
  })
})

describe('runParams', () => {
  it('sends only what was entered, numbers and booleans as such', () => {
    expect(runParams({ lr: '0.5', epochs: '', shuffle: 'true', mode: 'slow', code: '007' }))
      .toEqual({ lr: 0.5, shuffle: true, mode: 'slow', code: '007' })
  })
})
