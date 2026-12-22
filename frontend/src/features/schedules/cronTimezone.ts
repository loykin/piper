// The server evaluates every cron expression in UTC
// (internal/runlifecycle/schedule.go); Next Run and Last Run are shown in the
// viewer's local time. Every place a cron expression is entered (CronField) or
// shown says so.
export const CRON_TIMEZONE_HINT =
  'Evaluated in UTC: 0 2 * * * fires at 02:00 UTC. Next Run is shown in your local time.'
