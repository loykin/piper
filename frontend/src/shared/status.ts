import type { StatusTone } from '@loykin/designkit'

/**
 * The one place a backend status gets its meaning. The colors are DesignKit's
 * status tokens, which have a light and a dark value; pages and features pick a
 * tone (via `statusTone` for a backend status string, or directly for a UI
 * meaning like "this action cancels something") and use the class sets below.
 */

// Every status string the backend sends (runs, steps, notebooks, services,
// executions, volumes, integrations, Member connections). An
// unlisted status renders neutral grey, so `status.test.ts` fails when one
// the UI shows is missing here.
const STATUS_TONE: Record<string, StatusTone> = {
  // finished well
  success: 'success',
  succeeded: 'success',
  done: 'success',
  ready: 'success',
  healthy: 'success',
  enabled: 'success',
  connected: 'success',
  synced: 'success',
  delivered: 'success',
  started: 'success',
  // in progress
  running: 'info',
  provisioning: 'info',
  starting: 'info',
  bound: 'info',
  syncing: 'info',
  delivering: 'info',
  // failed
  failed: 'danger',
  timed_out: 'danger',
  conflicted: 'danger',
  dead: 'danger',
  unreachable: 'danger',
  disconnected: 'danger',
  unavailable: 'danger',
  // needs attention
  skipped: 'warning',
  degraded: 'warning',
  awaiting_approval: 'warning',
  retrying: 'warning',
  canceled: 'warning',
  cancelled: 'warning',
  denied: 'warning',
  cancelling: 'warning',
  stopping: 'warning',
  // waiting / at rest
  pending: 'neutral',
  queued: 'neutral',
  stopped: 'neutral',
  released: 'neutral',
  disabled: 'neutral',
  never_connected: 'neutral',
}

/** Every status the table above knows — for the coverage test. */
export const KNOWN_STATUSES = Object.keys(STATUS_TONE)

/** Maps a backend run/step/notebook/service status to its tone. */
export function statusTone(status: string): StatusTone {
  return STATUS_TONE[status] ?? 'neutral'
}

/** Statuses that are still changing and get a pulsing indicator. */
export const LIVE_STATUSES = new Set(['running', 'provisioning', 'starting', 'stopping', 'cancelling', 'syncing', 'delivering', 'retrying'])

/** Foreground text. */
export const toneText: Record<StatusTone, string> = {
  success: 'text-success',
  info: 'text-info',
  danger: 'text-destructive',
  warning: 'text-warning',
  neutral: 'text-muted-foreground',
}

/** Solid fill for small markers (step dots, live indicators). */
export const toneFill: Record<StatusTone, string> = {
  success: 'bg-success',
  info: 'bg-info',
  danger: 'bg-destructive',
  warning: 'bg-warning',
  neutral: 'bg-muted-foreground',
}

/** Outline plus faint surface, for bordered cards such as DAG nodes. */
export const toneOutline: Record<StatusTone, string> = {
  success: 'border-success bg-success-muted',
  info: 'border-info bg-info-muted',
  danger: 'border-destructive bg-destructive-muted',
  warning: 'border-warning bg-warning-muted',
  neutral: 'border-border bg-muted',
}

/** Icon-only row/header action whose meaning is carried by color (cancel, retry, rerun). */
export const toneAction: Record<StatusTone, string> = {
  success: 'text-success hover:bg-success-muted',
  info: 'text-info hover:bg-info-muted',
  danger: 'text-destructive hover:bg-destructive-muted',
  warning: 'text-warning hover:bg-warning-muted',
  neutral: 'text-muted-foreground hover:bg-muted',
}

/** Inline notice box for a non-fatal condition (degraded backend, disabled integration). */
export const warningNotice = 'rounded-md border border-warning/30 bg-warning-muted text-warning'
