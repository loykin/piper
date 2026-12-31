import { describe, expect, it } from 'vitest'
import { draftOfRetention, passText, periodText, previewText, readDraft, secondsText, type PeriodDraft } from './periods'

const days = (days: string): PeriodDraft => ({ mode: 'days', days })
const never: PeriodDraft = { mode: 'never', days: '7' }
const installation: PeriodDraft = { mode: 'installation', days: '7' }

describe('the periods of a project', () => {
  it('keeps never and the installation apart', () => {
    for (const saved of [{ files_days: null, run_days: 0 }, { files_days: 30, run_days: 90 }, { files_days: 0, run_days: null }]) {
      expect(readDraft(draftOfRetention(saved)).periods).toEqual(saved)
    }
    expect(readDraft({ files: never, runs: installation }).periods).toEqual({ files_days: 0, run_days: null })
  })

  it('refuses what the server refuses', () => {
    for (const text of ['', '0', '-1', '1.5', '1e3', 'x', '36501']) {
      expect(readDraft({ files: days(text), runs: never })).toEqual({ errors: { files: expect.any(String), runs: undefined } })
    }
    expect(readDraft({ files: days('31'), runs: days('30') }).errors.files).toContain('30 days')
    expect(readDraft({ files: days('31'), runs: never }).periods).toEqual({ files_days: 31, run_days: 0 })
    expect(readDraft({ files: days('30'), runs: days('30') }).errors).toEqual({})
  })

  it('names periods', () => {
    expect([0, 86400, 7776000, 7200, 5400].map(secondsText)).toEqual(['never', '1 day', '90 days', '2 hours', '90 minutes'])
    expect(periodText(null, 7776000)).toBe('Follow the installation (90 days)')
    expect([periodText(0, 1), periodText(1, 1)]).toEqual(['Never', '1 day'])
  })

  it('tells what goes and what stays', () => {
    const none = { keep: 0, in_use: 0, newest: 0 }
    expect(previewText({ files: 0, runs: 0, kept: none })).toBe('The next pass deletes nothing.')
    expect(previewText({ files: 1, runs: 12, oldest: '2026-01-02T12:00:00Z', kept: { keep: 2, in_use: 1, newest: 0 } }))
      .toMatch(/^The next pass deletes the files of 1 run and 12 whole runs, the oldest from .*2026.*\. 3 due runs are kept: 2 marked Keep, 1 in use\.$/)
    expect(passText({ at: '', files: 0, runs: 1, failed: false })).toBe('Deleted 1 whole run.')
    expect(passText({ at: '', files: 0, runs: 0, failed: true })).toMatch(/^Deleted nothing\. Something/)
  })
})
