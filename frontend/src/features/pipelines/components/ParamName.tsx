import { paramHint, type TemplateParam } from '../params'

/** A parameter's name in a table, with what the template says of it. `listed`: the field beside it offers the choices. */
export function ParamName({ param, listed }: { param: TemplateParam; listed: boolean }) {
  const hint = paramHint(param, listed)
  return (
    <span className="min-w-0">
      <span className="wrap-anywhere font-mono text-xs">{param.name}</span>
      {hint && <span className="block text-xs text-muted-foreground">{hint}</span>}
    </span>
  )
}
