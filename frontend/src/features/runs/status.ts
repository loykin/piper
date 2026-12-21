import type { Run, Step } from './types'

/** A run that can still change: its steps run, its artifacts and logs grow. */
export function isRunLive(status: Run['status'] | undefined): boolean {
  return status === 'running' || status === 'scheduled'
}

/**
 * How often a run's steps are refetched: fast while a step is running or
 * pending, slower while the run is live between steps, never once the run
 * is finished (its steps no longer change; a retry makes it live again).
 */
export function stepsRefetchInterval(runLive: boolean, steps: Step[] | undefined): number | false {
  if (!runLive) return false
  return (steps ?? []).some(s => s.status === 'running' || s.status === 'pending') ? 2000 : 5000
}
