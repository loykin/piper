import type { Service } from './types'

/**
 * Which actions a service offers, shared by the list row and the detail panel.
 * A failed service never came up: it can be redeployed from its stored YAML
 * (Retry) or removed to the History tab (Delete) — "Stop" has nothing to stop.
 */
export function serviceActions(status: Service['status'] | string) {
  const failed = status === 'failed'
  return {
    restart: status === 'running' || failed,
    restartLabel: failed ? 'Retry' : 'Restart Same Model',
    stop: status !== 'stopped' && !failed,
    remove: status === 'stopped' || failed,
  }
}
