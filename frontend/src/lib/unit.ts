// Numbers with the unit their pipeline declares. @loykin/unit has the names it knows;
// another one, such as 건 or dB, is written after the number.
import { formatUnit, isUnitType, type FormatterOptions } from '@loykin/unit'
import { fmtMetric } from './format'

function decimalsOf(value: number): number {
  const [digits, exponent = '0'] = String(value).split('e')
  return Math.min(12, Math.max(0, (digits.split('.')[1]?.length ?? 0) - Number(exponent)))
}

/** `value` with every digit up to `digits` significant ones, where the unit does not choose a larger one, such as KB, itself. */
function format(value: number, options: FormatterOptions, digits: number): string {
  const scale = Number.parseFloat(formatUnit(1000, options).replaceAll(',', '')) / 1000
  if (scale !== 1 && scale !== 100) return formatUnit(value, options)
  return formatUnit(value, { ...options, decimals: decimalsOf(Number((value * scale).toPrecision(digits))) })
}

const optionsOf = (unit: string): FormatterOptions => isUnitType(unit)
  ? { unit }
  : { unit: 'none', suffix: /^[A-Za-z]/.test(unit) ? ` ${unit}` : unit }

export function fmtWithUnit(value: number, unit?: string, digits = 6): string {
  if (!unit) return digits === 6 ? fmtMetric(value) : value.toLocaleString(undefined, { maximumSignificantDigits: digits })
  return format(value, optionsOf(unit), digits)
}

/** The unit the numbers along an axis are written with. Words would run into each other there; the bars and tooltips have them. */
export const axisUnit = (unit?: string) => unit && (isUnitType(unit) || unit.length === 1) ? unit : undefined

/** A difference, with its sign. Two percentages differ in percentage points: "%" would read as a change of the ratio. */
export function fmtDifference(difference: number, unit?: string): string {
  if (!unit) return (difference > 0 ? '+' : '') + fmtMetric(difference)
  if (unit === 'percentunit') return fmtDifference(difference * 100, 'percent')
  return format(difference, { ...optionsOf(unit === 'percent' ? 'percentpoint' : unit), signed: true }, 6)
}
