// Schedule times are entered in the viewer's local time with
// <input type="datetime-local"> and sent to the server as UTC ISO timestamps.

/** A datetime-local value ("2026-05-29T10:00") as an ISO timestamp; '' if empty or invalid. */
export function localInputToISO(local: string): string {
  if (!local) return ''
  const d = new Date(local)
  return Number.isNaN(d.getTime()) ? '' : d.toISOString()
}

/** A Date as a datetime-local value in the viewer's local time, to the minute. */
export function toLocalInput(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
}
