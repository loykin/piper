import { fmtDay } from '@/lib/format'
import type { PutRetentionRequest, RetentionPass, RetentionPreview } from './types'

const MAX_DAYS = 36500

export type PeriodMode = 'installation' | 'never' | 'days'

/** One period as the form has it. */
export interface PeriodDraft { mode: PeriodMode; days: string }

export interface PeriodsDraft { files: PeriodDraft; runs: PeriodDraft }

const draftOf = (days: number | null): PeriodDraft =>
  days === null ? { mode: 'installation', days: '' } : days === 0 ? { mode: 'never', days: '' } : { mode: 'days', days: String(days) }

export const draftOfRetention = (saved: PutRetentionRequest): PeriodsDraft =>
  ({ files: draftOf(saved.files_days), runs: draftOf(saved.run_days) })

/** The days of a draft, or undefined when what was typed is no period. */
export function draftDays({ mode, days }: PeriodDraft): number | null | undefined {
  if (mode === 'installation') return null
  if (mode === 'never') return 0
  const n = Number(days)
  return /^\d+$/.test(days.trim()) && n >= 1 && n <= MAX_DAYS ? n : undefined
}

/** What to send, or what is wrong with a field. */
export function readDraft(draft: PeriodsDraft): { periods?: PutRetentionRequest; errors: { files?: string; runs?: string } } {
  const files_days = draftDays(draft.files)
  const run_days = draftDays(draft.runs)
  const wrong = `Enter a whole number of days from 1 to ${MAX_DAYS}.`
  if (files_days === undefined || run_days === undefined) {
    return { errors: { files: files_days === undefined ? wrong : undefined, runs: run_days === undefined ? wrong : undefined } }
  }
  if (files_days && run_days && files_days > run_days) {
    return { errors: { files: `Files cannot be kept longer than their run (${days(run_days)}).` } }
  }
  return { periods: { files_days, run_days }, errors: {} }
}

const count = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`
const days = (n: number) => count(n, 'day')

/** A period of the installation, which its config gives as a duration. */
export function secondsText(seconds: number): string {
  if (seconds === 0) return 'never'
  if (seconds % 86400 === 0) return days(seconds / 86400)
  if (seconds % 3600 === 0) return count(seconds / 3600, 'hour')
  return count(Math.round(seconds / 60), 'minute')
}

export const periodText = (own: number | null, installation: number): string =>
  own === null ? `Follow the installation (${secondsText(installation)})` : own === 0 ? 'Never' : days(own)

export const deletesSomething = (preview: RetentionPreview) => preview.files + preview.runs > 0

/** "Files of 41 runs and 12 whole runs, the oldest from 2 January." */
export function previewText({ files, runs, oldest, kept }: RetentionPreview): string {
  const parts = [files > 0 && `the files of ${count(files, 'run')}`, runs > 0 && count(runs, 'whole run')].filter(Boolean)
  const held = kept.keep + kept.in_use + kept.newest
  const reasons = [
    kept.keep > 0 && `${kept.keep} marked Keep`,
    kept.in_use > 0 && `${kept.in_use} in use`,
    kept.newest > 0 && `${kept.newest} the newest success of ${kept.newest === 1 ? 'its pipeline' : 'their pipelines'}`,
  ].filter(Boolean)
  return [
    parts.length ? `The next pass deletes ${parts.join(' and ')}, the oldest from ${fmtDay(oldest)}.` : 'The next pass deletes nothing.',
    held > 0 && `${held} due ${held === 1 ? 'run is' : 'runs are'} kept: ${reasons.join(', ')}.`,
  ].filter(Boolean).join(' ')
}

export function passText({ files, runs, failed }: RetentionPass): string {
  const parts = [files > 0 && `files of ${count(files, 'run')}`, runs > 0 && count(runs, 'whole run')].filter(Boolean)
  return `${parts.length ? `Deleted ${parts.join(' and ')}.` : 'Deleted nothing.'}${failed ? ' Something that is due could not be deleted. The next pass tries again; the log of the server says why.' : ''}`
}

