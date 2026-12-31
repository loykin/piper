import { describe, expect, it } from 'vitest'
import { axisUnit, fmtDifference, fmtWithUnit } from './unit'

describe('numbers with a unit', () => {
  it('keeps the digits that tell runs apart', () => {
    expect(fmtWithUnit(94.64131234, 'percent')).toBe('94.6413%')
    expect(fmtWithUnit(0.9464131234, 'percentunit')).toBe('94.6413%')
    expect(fmtWithUnit(3, 'percent')).toBe('3%')
    expect(fmtWithUnit(12.3456789, 'ms')).toBe('12.3457 ms')
    expect(fmtWithUnit(94.64131234, 'percent', 12)).toBe('94.64131234%')
    expect(fmtWithUnit(0.0000012, 'percent')).toBe('0.0000012%')
  })

  it('leaves a unit that scales to choose its own', () => {
    expect(fmtWithUnit(1_500_000, 'bytes')).toBe('1.5 MB')
  })

  it('writes a unit it does not know after the number', () => {
    expect([fmtWithUnit(12, '건'), fmtWithUnit(3.25, 'dB'), fmtWithUnit(0.5, '%')]).toEqual(['12건', '3.25 dB', '0.5%'])
  })

  it('writes a number without a unit as before', () => {
    expect([fmtWithUnit(0.123456789), fmtWithUnit(1234567)]).toEqual(['0.123457', '1234567'])
  })

  it('leaves words out of an axis', () => {
    expect(['percent', '건', 'parts', undefined].map(axisUnit)).toEqual(['percent', '건', undefined, undefined])
  })

  it('gives differences of percentages in percentage points', () => {
    expect(fmtDifference(-0.31234, 'percent')).toBe('-0.31234%p')
    expect(fmtDifference(0.02, 'percentunit')).toBe('+2%p')
    expect(fmtDifference(3, '건')).toBe('+3건')
    expect(fmtDifference(1.5)).toBe('+1.5')
    expect(fmtDifference(0, 'percent')).toBe('0%p')
  })
})
