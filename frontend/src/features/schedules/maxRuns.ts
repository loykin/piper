import { z } from 'zod'

/**
 * Form field for the finished runs a schedule keeps (`max_runs`). Blank means
 * 0 (keep all).
 */
export const maxRunsField = z.string().trim().refine(
  value => value === '' || (Number.isInteger(Number(value)) && Number(value) >= 0),
  'Runs to Keep must be a whole number, 0 or more.',
)

/** Converts a validated `maxRunsField` value to the API's `max_runs`. */
export function toMaxRuns(value: string): number {
  return value.trim() === '' ? 0 : Number(value)
}
