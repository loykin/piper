import { Plus, Trash2 } from 'lucide-react'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@loykin/designkit'
import { Button } from '@/components/ui/button'
import { IconButton } from '@/components/ui/icon-button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { toneText } from '@/shared/status'
import type { TemplateParam } from '../params'
import { trialColumns, trialsFromJson, trialsFromRows, type TrialsDraft } from '../trials'

/** The trials of a sweep, one run per row, as a table or as the JSON that is sent. */
export function TrialsEditor({ params, value, onChange }: {
  params: TemplateParam[]
  value: TrialsDraft
  onChange: (value: TrialsDraft) => void
}) {
  const { rows } = value
  const columns = trialColumns(params, rows)
  const unknown = columns.slice(params.length).map(column => column.name)
  const grid = { gridTemplateColumns: `1.5rem repeat(${columns.length}, minmax(7rem, 1fr)) 2rem` }
  const setRows = (next: TrialsDraft['rows']) => onChange(trialsFromRows(params, next))

  return (
    <Tabs defaultValue="table">
      <TabsList variant="line">
        <TabsTrigger value="table" disabled={!!value.error}>Table</TabsTrigger>
        <TabsTrigger value="json">JSON</TabsTrigger>
      </TabsList>
      <TabsContent value="table" className="space-y-2">
        <p className="text-xs text-muted-foreground">
          {columns.length === 0
            ? 'This pipeline has no parameters to vary. Add them to its tasks in the template editor.'
            : 'Each row starts one run. An empty field keeps the value of the template, shown in it.'}
        </p>
        {columns.length > 0 && (
          <>
            <div className="space-y-2 overflow-x-auto p-1">
              <div className="grid items-center gap-2 text-xs text-muted-foreground" style={grid}>
                <span>#</span>
                {columns.map(({ name }) => <span key={name} className="truncate font-mono" title={name}>{name}</span>)}
              </div>
              {rows.map((row, i) => (
                <div key={i} className="grid items-center gap-2" style={grid}>
                  <span className="text-xs text-muted-foreground">{i + 1}</span>
                  {columns.map(({ name, values }) => (
                    <Input
                      key={name}
                      aria-label={`${name} of run ${i + 1}`}
                      placeholder={values.join(' / ')}
                      value={row[name] ?? ''}
                      onChange={event => setRows(rows.map((item, j) => j === i ? { ...item, [name]: event.target.value } : item))}
                    />
                  ))}
                  <IconButton
                    icon={<Trash2 />}
                    label={`Remove Run ${i + 1}`}
                    disabled={rows.length === 1}
                    onClick={() => setRows(rows.filter((_, j) => j !== i))}
                    className="text-destructive hover:bg-destructive/10"
                  />
                </div>
              ))}
            </div>
            <Button type="button" variant="outline" size="sm" onClick={() => setRows([...rows, { ...rows[rows.length - 1] }])}>
              <Plus size={14} className="mr-1.5" /> Add Run
            </Button>
          </>
        )}
      </TabsContent>
      <TabsContent value="json" className="space-y-2">
        <Textarea
          id="sweep-trials"
          aria-label="Trial Parameters JSON"
          className="min-h-44 font-mono"
          spellCheck={false}
          aria-invalid={!!value.error}
          value={value.json}
          onChange={event => onChange(trialsFromJson(event.target.value, value))}
        />
        <p className="text-xs text-muted-foreground">JSON array; each object becomes one run&apos;s params. An edit in the table writes all of it anew.</p>
      </TabsContent>
      {unknown.length > 0 && (
        <p className={`text-xs ${toneText.warning}`}>Not a parameter of this pipeline: {unknown.join(', ')}. Check the spelling, or read it in the command yourself.</p>
      )}
    </Tabs>
  )
}
