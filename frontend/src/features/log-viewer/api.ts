import type { StatsStatus } from '@/features/backends/types'
import { projectApi } from '@/lib/api'

/** The Member's statistics backends status, for the Log Viewer's degraded notice. */
export async function getStatsCapabilities(projectId: string): Promise<StatsStatus> {
  return projectApi(projectId).get<StatsStatus>('/stats/capabilities')
}
