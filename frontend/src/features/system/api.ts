export type { SystemSettings } from './types'
import type { SystemSettings } from './types'
import { projectApi } from '@/lib/api'

/** The settings of the Member that owns project `projectId`. Any project viewer. */
export async function getProjectSystemSettings(projectId: string): Promise<SystemSettings> {
  return projectApi(projectId).get<SystemSettings>('/system-settings')
}
