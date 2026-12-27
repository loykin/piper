export interface LogLine {
  id: number
  event_id?: string
  project_id: string
  ts: string
  stream: 'stdout' | 'stderr' | 'combined'
  line: string
}
