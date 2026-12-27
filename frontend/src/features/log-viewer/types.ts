/** `ts` is missing where the source has no time for a line. */
export interface LogLine {
  ts?: string
  stream: 'stdout' | 'stderr' | 'combined'
  line: string
}
