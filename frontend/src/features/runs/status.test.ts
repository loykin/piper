import { describe, expect, it } from 'vitest'
import { isRunLive, stepsRefetchInterval } from './status'
import type { Step } from './types'

const step = (status: Step['status']): Step => ({ project_id: 'p', run_id: 'r', step_name: status, status, attempts: 1 })

describe('isRunLive', () => {
  it('is true only for scheduled and running runs', () => {
    expect(isRunLive('running')).toBe(true)
    expect(isRunLive('scheduled')).toBe(true)
    for (const s of ['success', 'failed', 'canceled'] as const) expect(isRunLive(s)).toBe(false)
    expect(isRunLive(undefined)).toBe(false)
  })
})

describe('stepsRefetchInterval', () => {
  it('never polls the steps of a finished run', () => {
    expect(stepsRefetchInterval(false, [step('running')])).toBe(false)
    expect(stepsRefetchInterval(false, [step('done')])).toBe(false)
  })
  it('polls a live run fast while a step is running or pending', () => {
    expect(stepsRefetchInterval(true, [step('done'), step('pending')])).toBe(2000)
    expect(stepsRefetchInterval(true, [step('done')])).toBe(5000)
    expect(stepsRefetchInterval(true, undefined)).toBe(5000)
  })
})
