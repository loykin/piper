import type { Service } from './types'

/**
 * How a service can be started again, shared by the list row and the detail panel:
 * a failed one never came up, so it is a retry. Delete is offered in every state.
 */
export function serviceActions(status: Service['status'] | string) {
  const failed = status === 'failed'
  return {
    restart: status === 'running' || failed,
    restartLabel: failed ? 'Retry' : 'Restart Same Model',
  }
}

export const deleteDescription = (name: string) =>
  `"${name}" stops serving at once and leaves this list. History keeps a record of it; to serve the model again, deploy it again.`
