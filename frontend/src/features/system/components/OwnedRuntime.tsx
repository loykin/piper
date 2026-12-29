import type { ReactNode } from 'react'
import { DataBodyTemplate } from '@loykin/designkit'
import { useProjectSystemSettings } from '@/features/system/hooks'
import { QueryErrorNotice } from '@/shared/components/QueryErrorNotice'
import { resourceState } from '@/shared/queryState'

/**
 * Renders a form whose fields and YAML depend on the runtime this Piper
 * installation owns. It waits for the settings rather than guessing one.
 * `namespace` is the first one the server allows, if it names any.
 */
export function OwnedRuntime({ children }: { children: (runtime: string, namespace: string | undefined) => ReactNode }) {
  const settingsQuery = useProjectSystemSettings()
  const runtime = settingsQuery.data?.runtime
  if (runtime) return children(runtime.type, runtime.namespaces?.[0])
  const state = resourceState(settingsQuery)
  return (
    <DataBodyTemplate.Group layout="stacked">
      {state === 'failed' ? (
        <QueryErrorNotice message="Failed to load system settings" error={settingsQuery.error} onRetry={() => void settingsQuery.refetch()} />
      ) : (
        <p className="text-sm text-muted-foreground">{state === 'loading' ? 'Loading…' : 'System settings are not available.'}</p>
      )}
    </DataBodyTemplate.Group>
  )
}
