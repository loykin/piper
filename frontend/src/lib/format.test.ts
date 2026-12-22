import { describe, expect, it } from 'vitest'
import { fmtBytes, fmtDate, fmtDateUTC, fmtDuration } from './format'

describe('fmtDate', () => {
  it('treats Go zero time and missing values as absent', () => {
    expect(fmtDate('0001-01-01T00:00:00Z')).toBe('—')
    expect(fmtDate(undefined)).toBe('—')
    expect(fmtDate('not a date')).toBe('—')
  })
})

describe('fmtDateUTC', () => {
  it('shows the time in UTC whatever the local zone, and says so', () => {
    const shown = fmtDateUTC('2026-01-02T03:04:05+09:00')
    expect(shown).toBe(`${new Date(2026, 0, 1, 18, 4, 5).toLocaleString()} UTC`)
    expect(fmtDateUTC('0001-01-01T00:00:00Z')).toBe('—')
  })
})

describe('fmtBytes', () => {
  it('uses binary units', () => {
    expect(fmtBytes(512)).toBe('512 B')
    expect(fmtBytes(1536)).toBe('1.5 KiB')
    expect(fmtBytes(20 * 1024 * 1024)).toBe('20 MiB')
    expect(fmtBytes(-1)).toBe('—')
  })
})

describe('fmtDuration', () => {
  const start = '2026-12-20T10:00:00Z'
  it('picks the unit from the length', () => {
    expect(fmtDuration(start, '2026-12-20T10:00:00.850Z')).toBe('850ms')
    expect(fmtDuration(start, '2026-12-20T10:00:12.300Z')).toBe('12.3s')
    expect(fmtDuration(start, '2026-12-20T10:04:30Z')).toBe('4.5m')
    expect(fmtDuration(start, '2026-12-20T12:00:00Z')).toBe('2.0h')
  })
  it('has no duration without a start, and never a negative one', () => {
    expect(fmtDuration(undefined, start)).toBe('—')
    expect(fmtDuration('0001-01-01T00:00:00Z', start)).toBe('—')
    expect(fmtDuration('2026-12-20T10:00:01Z', start)).toBe('0ms')
  })
})
