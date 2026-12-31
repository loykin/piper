import { useState } from 'react'
import { PanelTemplate } from '@loykin/designkit'
import { useSidePanel } from '@loykin/side-panel'
import { Button } from '@/components/ui/button'
import { useProjectId } from '@/features/projects/context'
import { useNavigate } from '@/lib/router'
import { PanelCloseButton } from '@/shared/components/PanelPlaceholder'
import { useExperimentCharts } from '../hooks'
import { useExperimentComparison } from '../useExperimentComparison'
import { DescriptionText } from './ExperimentDescription'
import { DifferencesOnlyButton, ExperimentNotices, ExperimentRuns } from './ExperimentRuns'
import { RunDetailPanel } from './RunDetailPanel'

export function ExperimentDetailPanel({ experiment }: { experiment: string }) {
  const { open } = useSidePanel()
  const navigate = useNavigate()
  const projectId = useProjectId()
  const [baselineId, setBaselineId] = useState<string>()
  const comparison = useExperimentComparison(experiment)
  const description = useExperimentCharts(experiment).data?.description
  const count = comparison.rows.length

  function openCharts() {
    const search = baselineId ? `?baseline=${encodeURIComponent(baselineId)}` : ''
    void navigate(`/projects/${projectId}/experiments/${encodeURIComponent(experiment)}/compare${search}`)
  }

  return (
    <PanelTemplate
      eyebrow="Experiment"
      title={experiment}
      actions={
        <>
          <DifferencesOnlyButton comparison={comparison} />
          <Button size="sm" onClick={openCharts}>Open Charts</Button>
          <PanelCloseButton />
        </>
      }
      footer={
        <p className="text-xs text-muted-foreground">
          {count} run{count !== 1 ? 's' : ''} · Select a run to compare metrics. Highlighted inputs differ from defaults.
        </p>
      }
    >
      <PanelTemplate.Section>
        {description && <DescriptionText text={description} />}
        <ExperimentNotices comparison={comparison} />
        <ExperimentRuns
          comparison={comparison}
          baselineId={baselineId}
          onBaselineChange={setBaselineId}
          onOpenRun={id => open(<RunDetailPanel id={id} />, { size: 480 })}
        />
      </PanelTemplate.Section>
    </PanelTemplate>
  )
}
