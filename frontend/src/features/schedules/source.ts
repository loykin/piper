import type { Schedule } from './types'

/**
 * The pipeline text a schedule runs. A schedule holds exactly one of its own
 * raw `pipeline_yaml` or a `template_version_id`: a schedule deployed from a
 * template version has no YAML of its own, so its text is the version's
 * (`versionYaml`, empty until loaded).
 */
export function schedulePipelineYaml(schedule: Pick<Schedule, 'pipeline_yaml' | 'template_version_id'> | undefined, versionYaml: string | undefined): string {
  if (!schedule) return ''
  return schedule.template_version_id ? (versionYaml ?? '') : schedule.pipeline_yaml ?? ''
}
