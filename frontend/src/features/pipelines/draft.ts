// The template editor's draft: the YAML text, which is what Submit sends, and
// the Design model read from it. A YAML edit reads the model again; a Design
// edit writes the whole text again. Nothing else changes either of them.
import {
  buildPipelineDraftYaml, findPipelineDraftYamlDifference, parsePipelineDraftYaml,
  type PipelineDraft, type PipelineSourceDraft,
} from './editor'
import { errorMessage } from '@/lib/format'

export interface TemplateDraft {
  yaml: string
  /** What `yaml` says, as far as Design models it (the last readable text's, while `parseError` is set). */
  design: PipelineDraft
  /** Why `yaml` does not parse; '' when it does. */
  parseError: string
  /** The first value a Design edit would lose or change for the server; null when there is none. */
  difference: string | null
  /** Whether a Design edit would drop comments or formatting of `yaml`. */
  reformats: boolean
}

/** Whether Design can show and edit the draft. */
export function designable(draft: TemplateDraft): boolean {
  return !draft.parseError && draft.difference === null
}

/**
 * The draft for a text as opened or typed. `source` is the workspace chosen
 * before editing; it applies to tasks added to a text that names none.
 */
export function draftFromYaml(yaml: string, source: PipelineSourceDraft | undefined, last?: PipelineDraft): TemplateDraft {
  try {
    const parsed = parsePipelineDraftYaml(yaml)
    const design = { ...parsed, source: parsed.source ?? source }
    return { yaml, design, parseError: '', difference: findPipelineDraftYamlDifference(yaml, design), reformats: buildPipelineDraftYaml(design) !== yaml }
  } catch (err) {
    return { yaml, design: last ?? parsePipelineDraftYaml(''), parseError: errorMessage(err), difference: null, reformats: false }
  }
}

/** The draft after a Design edit; an edit that returns the same model is none. Only a designable draft is edited here. */
export function editDraft(draft: TemplateDraft, design: PipelineDraft): TemplateDraft {
  if (design === draft.design) return draft
  return { yaml: buildPipelineDraftYaml(design), design, parseError: '', difference: null, reformats: false }
}
