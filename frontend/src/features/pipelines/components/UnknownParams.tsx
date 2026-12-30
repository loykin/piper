import { toneText } from '@/shared/status'
import type { TemplateParam } from '../params'

/** Warns of parameter names a pipeline does not have; nothing without any. */
export function UnknownParams({ params, names }: { params: TemplateParam[]; names: string[] }) {
  return names.length > 0 && (
    <p className={`text-sm ${toneText.warning}`}>Not a parameter of this pipeline: {names.join(', ')}. {params.some(param => param.declared)
      ? 'It declares its parameters, so the server refuses other names.'
      : 'Check the spelling, or read it in the command yourself.'}</p>
  )
}
