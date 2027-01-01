// JSON and YAML whose integers keep every digit. A number holds them only up to
// 2^53, and a parameter can be larger, such as a seed made of a time: those
// become a bigint, which JSON.stringify writes as it is once this file is loaded.
import { parse, type DocumentOptions, type ParseOptions, type SchemaOptions, type ToJSOptions } from 'yaml'

// What ES2026 adds to JSON and TypeScript does not know yet.
const exactJSON = JSON as unknown as {
  rawJSON: (text: string) => object
  isRawJSON: (value: unknown) => boolean
  parse: (text: string, reviver: (key: string, value: unknown, context?: { source?: string }) => unknown) => unknown
}

Object.defineProperty(BigInt.prototype, 'toJSON', {
  configurable: true,
  value(this: bigint) { return exactJSON.rawJSON(String(this)) },
})

/** What a replacer of JSON.stringify gets for a bigint. */
export const isRawNumber = (value: unknown) => exactJSON.isRawJSON(value)

export function parseExactJSON(text: string): unknown {
  return exactJSON.parse(text, (_, value, context) =>
    typeof value === 'number' && !Number.isSafeInteger(value) && /^-?\d+$/.test(context?.source ?? '') ? BigInt(context!.source!) : value)
}

export function parseExactYAML(text: string, options: ParseOptions & DocumentOptions & SchemaOptions & ToJSOptions): unknown {
  return parse(text, (_, value: unknown) => typeof value === 'bigint' && Number.isSafeInteger(Number(value)) ? Number(value) : value,
    { ...options, intAsBigInt: true })
}
