import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { toneText } from '@/shared/status'
import type { TemplateParam } from '../params'
import { combinationCount, combinations, listValues, MAX_SWEEP_RUNS, type TrialRow } from '../trials'
import { ParamName } from './ParamName'

const grid = { gridTemplateColumns: 'minmax(8rem, 1.4fr) minmax(6rem, 1fr) minmax(14rem, 3fr)' }
const plural = (count: number) => `${count} ${count === 1 ? 'run' : 'runs'}`

/** Lists of values by parameter, and the runs that all their combinations make. */
export function ValueLists({ params, texts, onTexts, replaces, onFill }: {
  params: TemplateParam[]
  /** The text of each list, by parameter. */
  texts: Record<string, string>
  /** The texts after an edit, and how many runs they make. */
  onTexts: (texts: Record<string, string>, runs: number) => void
  /** How many runs with something entered the combinations would replace. */
  replaces: number
  onFill: (runs: TrialRow[]) => void
}) {
  const listsOf = (from: Record<string, string>) => params
    .map(param => ({ param, values: listValues(from[param.name] ?? '', param.isText) }))
    .filter(list => list.values.length > 0)
  const lists = listsOf(texts)
  const count = combinationCount(lists)
  const tooMany = count > MAX_SWEEP_RUNS

  return (
    <>
      <p className="text-sm text-muted-foreground">
        List the values to try, separated by commas. Every combination becomes one run. A parameter without a list keeps the template value.
      </p>
      <div className="space-y-2 overflow-x-auto p-1">
        <div className="grid items-center gap-2 text-xs text-muted-foreground" style={grid}>
          <span>Parameter</span>
          <span>Template</span>
          <span>Values</span>
        </div>
        {params.map(param => (
          <div key={param.name} className="grid items-center gap-2" style={grid}>
            <ParamName param={param} listed={false} />
            <span className="wrap-anywhere font-mono text-xs text-muted-foreground">{param.values.join(' / ') || '—'}</span>
            <Input
              aria-label={`Values of ${param.name}`}
              value={texts[param.name] ?? ''}
              onChange={event => {
                const next = { ...texts, [param.name]: event.target.value }
                onTexts(next, combinationCount(listsOf(next)))
              }}
            />
          </div>
        ))}
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <Button type="button" variant="outline" size="sm" disabled={count === 0 || tooMany} onClick={() => onFill(combinations(lists))}>
          Fill Table
        </Button>
        {count > 0 && (
          <p className={`text-sm ${tooMany ? toneText.warning : 'text-muted-foreground'}`}>
            {lists.map(list => list.values.length).join(' × ')} = {plural(count)}.
            {tooMany && ` A sweep starts at most ${MAX_SWEEP_RUNS}.`}
            {!tooMany && replaces > 0 && ` They replace the ${plural(replaces)} in the table.`}
          </p>
        )}
      </div>
    </>
  )
}
