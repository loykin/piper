// The page of an experiment as a file: what the API stores, and the name it had.
import { z } from 'zod'
import { BOARD_COLUMNS, MAX_CHARTS } from './chartBoard'
import type { ExperimentChart } from './types'

const VERSION = 1

const chart = z.object({
  id: z.string().min(1),
  type: z.enum(['bars', 'curve', 'scatter', 'stacked', 'grouped', 'pie', 'line', 'histogram', 'table', 'output']),
  title: z.string().optional(),
  file: z.string().optional(),
  y: z.array(z.string()),
  x: z.string().optional(),
  series: z.string().optional(),
  goal: z.enum(['lowest', 'highest']).optional(),
  colors: z.record(z.string(), z.string().regex(/^#[0-9a-f]{6}$/i, 'must be #rrggbb')).optional(),
  layout: z.object({ x: z.int().min(0), y: z.int().min(0), w: z.int().min(1), h: z.int().min(1) })
    .refine(({ x, w }) => x + w <= BOARD_COLUMNS, `must be inside ${BOARD_COLUMNS} columns`),
}).refine(({ type, y }) => y.length > 0 || type === 'table' || type === 'output', { path: ['y'], message: 'must name what to draw' }) satisfies z.ZodType<ExperimentChart>

const pageFile = z.object({
  version: z.literal(VERSION, `must be ${VERSION}`),
  description: z.string().optional(),
  charts: z.array(chart).max(MAX_CHARTS)
    .refine(charts => new Set(charts.map(({ id }) => id)).size === charts.length, 'have an id twice'),
})

export function writePageFile(experiment: string, page: { description?: string; charts: ExperimentChart[] }): string {
  return JSON.stringify({ version: VERSION, experiment, description: page.description ?? '', charts: page.charts }, null, 2)
}

/** What a file puts on the page. The names in it need not exist here. Throws what is wrong with it. */
export function readPageFile(text: string): { description?: string; charts: ExperimentChart[] } {
  let json: unknown
  try {
    json = JSON.parse(text)
  } catch {
    throw new Error('It is not JSON.')
  }
  const { data, error } = pageFile.safeParse(json)
  if (error) {
    const [{ path, message }] = error.issues
    throw new Error(`${path.length > 0 ? `${path.join('.')}: ` : ''}${message}`)
  }
  return { description: data.description || undefined, charts: data.charts }
}
