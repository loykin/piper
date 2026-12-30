import { useState } from 'react'
import { FilterInput } from '@loykin/filter-input'
import { useTextFilter } from '@/shared/hooks/useTextFilter'
import { Plus, Trash2 } from 'lucide-react'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@loykin/designkit'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { toneText } from '@/shared/status'
import type { TemplateParam } from '../params'
import {
  blankRun, editTrial, MAX_SWEEP_RUNS, renameTrial, trialParameters, trialsFromJson, trialsFromRuns, type TrialRow, type TrialsDraft,
} from '../trials'
import { ParamInput } from './ParamInput'
import { ParamName } from './ParamName'
import { ValueLists } from './ValueLists'

/** The trials of a sweep, one run per column, as a table or as the JSON that is sent. */
export function TrialsEditor({ params, value, onChange }: {
  params: TemplateParam[]
  value: TrialsDraft
  onChange: (value: TrialsDraft) => void
}) {
  const { runs } = value
  const [tab, setTab] = useState('table')
  const parameters = trialParameters(params, runs)
  const [search, setSearch] = useState('')
  const [overridesOnly, setOverridesOnly] = useState(false)
  const matches = useTextFilter(parameters, search, param => param.name)
  const visible = overridesOnly ? matches.filter(param => runs.some(run => Object.hasOwn(run.params, param.name))) : matches
  const unknown = parameters.slice(params.length).map(param => param.name)
  const grid = { gridTemplateColumns: `minmax(8rem, 1.4fr) minmax(6rem, 1fr) repeat(${runs.length}, minmax(7rem, 1fr))` }
  const setRuns = (next: TrialRow[]) => onChange(trialsFromRuns(next))

  return (
    <Tabs value={tab} onValueChange={next => setTab(String(next))}>
      <TabsList variant="line">
        <TabsTrigger value="table" disabled={!!value.error}>Table</TabsTrigger>
        {params.length > 0 && <TabsTrigger value="lists" disabled={!!value.error}>Value Lists</TabsTrigger>}
        <TabsTrigger value="json">JSON</TabsTrigger>
      </TabsList>
      <TabsContent value="table" className="space-y-2">
        <p className="text-sm text-muted-foreground">
          {parameters.length === 0
            ? 'This pipeline has no parameters to vary. Add them to its tasks in the template editor.'
            : 'Each run uses the template values unless you enter an override.'}
        </p>
        {parameters.length > 0 && (
          <>
            <div className="flex flex-wrap items-center gap-2">
              <FilterInput
                config={{ key: 'parameter', type: 'text', placeholder: 'Search parameters…', display: { size: 'sm' } }}
                value={search}
                onChange={query => setSearch(typeof query === 'string' ? query : '')}
              />
              <Button type="button" size="sm" variant={overridesOnly ? 'default' : 'outline'}
                aria-pressed={overridesOnly} onClick={() => setOverridesOnly(previous => !previous)}>
                Overrides Only
              </Button>
            </div>
            <div className="space-y-2 overflow-x-auto p-1">
              <div className="grid items-center gap-2 text-xs text-muted-foreground" style={grid}>
                <span>Parameter</span>
                <span>Template</span>
                {runs.map((_, i) => (
                  <div key={i} className="flex items-center justify-between">
                    Run {i + 1}
                    <IconButton
                      icon={<Trash2 />}
                      label={`Remove Run ${i + 1}`}
                      disabled={runs.length === 1}
                      onClick={() => setRuns(runs.filter((_, j) => j !== i))}
                      className="text-destructive hover:bg-destructive/10"
                    />
                  </div>
                ))}
              </div>
              <div className="grid items-center gap-2" style={grid}>
                <span className="col-span-2 text-xs text-muted-foreground">Name (optional)</span>
                {runs.map((run, i) => (
                  <Input key={i} aria-label={`Name of run ${i + 1}`} value={run.name}
                    onChange={event => onChange(renameTrial(value, i, event.target.value))} />
                ))}
              </div>
              {visible.length === 0 && <p className="text-sm text-muted-foreground">No matching parameters.</p>}
              {visible.map(param => (
                <div key={param.name} className="grid items-center gap-2" style={grid}>
                  <ParamName param={param} listed />
                  <span className="wrap-anywhere font-mono text-xs text-muted-foreground">{param.values.join(' / ') || '—'}</span>
                  {runs.map(({ params: row }, i) => (
                    <ParamInput
                      key={i}
                      param={param}
                      label={`${param.name} of run ${i + 1}`}
                      value={row[param.name]?.text ?? ''}
                      placeholder={row[param.name]?.text === '' ? '""' : undefined}
                      className={Object.hasOwn(row, param.name) ? 'border-primary' : undefined}
                      onChange={text => onChange(editTrial(value, i, param, text))}
                    />
                  ))}
                </div>
              ))}
            </div>
            <Button type="button" variant="outline" size="sm" disabled={runs.length >= MAX_SWEEP_RUNS} onClick={() => setRuns([...runs, blankRun])}>
              <Plus size={14} className="mr-1.5" /> Add Run
            </Button>
          </>
        )}
      </TabsContent>
      <TabsContent value="lists" className="space-y-2">
        <ValueLists
          params={params}
          replaces={runs.some(run => run.name || Object.keys(run.params).length > 0) ? runs.length : 0}
          onFill={next => { setRuns(next); setSearch(''); setOverridesOnly(true); setTab('table') }}
        />
      </TabsContent>
      <TabsContent value="json" className="space-y-2">
        <Textarea
          id="sweep-trials"
          aria-label="Trial Parameters JSON"
          className="min-h-44 font-mono"
          spellCheck={false}
          aria-invalid={!!value.error}
          value={value.json}
          onChange={event => onChange(trialsFromJson(event.target.value, value, params))}
        />
        <p className="text-sm text-muted-foreground">JSON array; each object is one run, with its params and an optional name. An edit in the table writes all of it anew. An empty text is &quot;&quot; here; an empty field in the table is no override.</p>
      </TabsContent>
      {unknown.length > 0 && (
        <p className={`text-sm ${toneText.warning}`}>Not a parameter of this pipeline: {unknown.join(', ')}. {params.some(param => param.declared)
          ? 'It declares its parameters, so the server refuses other names.'
          : 'Check the spelling, or read it in the command yourself.'}</p>
      )}
      {!value.error && <p className="text-sm text-muted-foreground">This sweep starts {runs.length} {runs.length === 1 ? 'run' : 'runs'}.</p>}
    </Tabs>
  )
}
