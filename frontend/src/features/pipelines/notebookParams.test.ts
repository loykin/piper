import { describe, expect, it } from 'vitest'
import { mergeParams, notebookParams } from './notebookParams'

describe('notebookParams', () => {
  it('reads plain values and names the rest', () => {
    expect(notebookParams([`import os
# learning = 1
lr = 0.01  # step size
epochs: int = 1_000
tiny=1e-3
fast = True
name = 'a # b'
empty = ""
layers = [64, 32]
rate = lr * 2
label = "3"
path = os.environ["HOME"]
none = None
multi = """x
if lr == 1:
    hidden = 5`, 'lr = -.5'])).toEqual({
      params: [
        { key: 'lr', value: '-0.5' }, { key: 'epochs', value: '1000' }, { key: 'tiny', value: '0.001' },
        { key: 'fast', value: 'true' }, { key: 'name', value: 'a # b' }, { key: 'empty', value: '' },
      ],
      skipped: ['layers', 'rate', 'label', 'path', 'none', 'multi'],
    })
  })

  it('keeps the values the task already has', () => {
    expect(mergeParams([{ key: 'lr', value: '5' }, { key: '', value: '' }], [{ key: 'lr', value: '1' }, { key: 'n', value: '2' }]))
      .toEqual([{ key: 'lr', value: '5' }, { key: 'n', value: '2' }])
  })
})
