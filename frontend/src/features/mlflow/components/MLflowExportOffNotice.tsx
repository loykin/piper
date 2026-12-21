import { useProjectSystemSettings } from '@/features/system/hooks'
import { warningNotice } from '@/shared/status'

/**
 * Says that the server that runs this project has MLflow export turned off
 * (integrations.mlflow.enabled), so an integration saved here exports
 * nothing. Renders nothing while the settings load or when export is on.
 * Every MLflow integration screen shows it: the list, the create and edit
 * forms, and the detail panel.
 */
export function MLflowExportOffNotice({ className = '' }: { className?: string }) {
  const settings = useProjectSystemSettings()
  if (settings.data?.integrations.mlflow.enabled !== false) return null
  return (
    <p className={`p-3 text-xs ${warningNotice} ${className}`} role="status">
      MLflow export is turned off on this server. Integrations are saved, but no runs are exported until an
      administrator sets <code className="font-mono">integrations.mlflow.enabled: true</code> in the server
      config.
    </p>
  )
}
