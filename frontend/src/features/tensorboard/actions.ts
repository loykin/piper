import type { TensorBoard } from './types'

/** How one can be started again, shared by the list row and the detail panel. */
export function tensorBoardActions(status: TensorBoard['status']) {
  return {
    restart: status !== 'starting',
    restartLabel: status === 'failed' ? 'Retry' : 'Restart',
  }
}

export const deleteDescription = (name: string) =>
  `"${name}" stops and leaves this list. The run and its files stay, so you can start it again from the run.`
