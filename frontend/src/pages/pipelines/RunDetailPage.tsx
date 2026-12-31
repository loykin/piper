import { useState } from 'react'
import { useParams, useNavigate } from '@/lib/router'
import { useProjectId } from '@/features/projects/context'
import { fmtDate } from '@/lib/format'
import { XCircle } from 'lucide-react'
import { DetailBodyTemplate, PageTopBar } from '@loykin/designkit'
import { IconButton } from '@/components/ui/icon-button'
import { isRunLive } from '@/features/runs/status'
import { useRun, useRunSteps, useCancelRun, useRerunRun, useRetryRun, useStepArtifacts } from '@/features/runs/hooks'
import StatusBadge from '@/shared/components/StatusBadge'
import RunDAG from '@/features/runs/components/RunDAG'
import { RerunButton, RetryButton } from '@/features/runs/components/RunActionButtons'
import { RunKeep } from '@/features/runs/components/RunKeep'
import { RunName } from '@/features/runs/components/RunName'
import { RunPipelineName } from '@/features/runs/components/RunPipelineName'
import { StepList } from '@/features/runs/components/StepList'
import { StepLog } from '@/features/runs/components/StepLog'
import { parseParams } from '@/features/runs/params'
import { ValuesPanel } from '@/features/runs/components/ValuesPanel'
import { MetricsPanel } from '@/features/runs/components/MetricsPanel'
import { ArtifactPanel } from '@/features/runs/components/ArtifactPanel'
import { MLflowRunLinks } from '@/features/mlflow/components/MLflowRunLinks'
import { RunActionConfirmDialog, type RunConfirmVerb } from '@/features/runs/components/RunActionConfirmDialog'
import { useConfirmAction } from '@/shared/hooks/useConfirmAction'
import { toneAction } from '@/shared/status'
import { CopyableId } from '@/shared/components/CopyableId'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { MutationErrors } from '@/shared/components/MutationErrors'
import { hasMutationError } from '@/shared/mutationErrors'
import { PageState } from '@/shared/components/PageState'
import { useCan } from '@/features/projects/access'

export default function RunDetailPage() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const projectId = useProjectId()
  const [chosenStep, setChosenStep] = useState<string | null>(null)
  const confirmation = useConfirmAction<RunConfirmVerb>()
  const can = useCan()
  const canCancel = can('POST /runs/{id}/cancel')
  const canRetry = can('POST /runs/{id}/retry')
  const canRerun = can('POST /runs/{id}/rerun')

  const runQuery = useRun(id!)
  const run = runQuery.data ?? null
  const runLive = isRunLive(run?.status)
  const { data: steps = [] } = useRunSteps(id!, runLive)
  // Until the user picks one: the step that failed, else the first.
  const selectedStep = chosenStep ?? (steps.find(s => s.status === 'failed') ?? steps[0])?.step_name ?? null
  const logStep = steps.find(s => s.step_name === selectedStep)

  const { data: allArtifacts = [] } = useStepArtifacts(id!, selectedStep, runLive)

  const { mutateAsync: cancelRun, isPending: cancellingRun } = useCancelRun()
  const rerun = useRerunRun()
  const retry = useRetryRun()
  const { mutate: rerunRun } = rerun

  if (!run) {
    return (
      <PageState
        query={runQuery}
        noun="run"
        topBar={<PageTopBar left={<PageCrumbs items={[id ?? '']} />} />}
      />
    )
  }

  return (
    <>
    <DetailBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={[id ?? '']} />} />}
      title={<RunPipelineName run={run} />}
      description={
        <span className="flex flex-wrap items-center gap-x-3">
          <span className="flex items-center gap-1.5">Name <RunName run={run} /></span>
          <CopyableId id={run.id} />
          <RunKeep run={run} />
          {run.scheduled_at && <span>Scheduled {fmtDate(run.scheduled_at)}</span>}
        </span>
      }
      status={<StatusBadge status={run.status} />}
      actions={(canCancel || canRetry || canRerun) && (
        <div className="flex items-center gap-0.5">
          {canCancel && (
            <IconButton icon={<XCircle />} label="Cancel Run"
              disabled={!isRunLive(run.status)}
              onClick={() => confirmation.requestAction('cancel')}
              className={toneAction.warning} />
          )}
          {canRetry && (
            <RetryButton run={run} pending={retry.isPending} onClick={() => retry.mutate(run.id)} />
          )}
          {canRerun && (
            <RerunButton run={run}
              onClick={() => rerunRun(run.id, { onSuccess: (data) => navigate(`/projects/${projectId}/runs/${data.run_id}`) })} />
          )}
        </div>
      )}
    >
      {hasMutationError([rerun, retry]) && (
        <DetailBodyTemplate.Section>
          <MutationErrors of={[rerun, retry]} />
        </DetailBodyTemplate.Section>
      )}
      <DetailBodyTemplate.Section>
        <RunDAG
          pipelineYaml={run.pipeline_yaml}
          steps={steps}
          selected={selectedStep}
          onSelectStep={setChosenStep}
        />
      </DetailBodyTemplate.Section>

      <DetailBodyTemplate.Section>
        <StepList
          steps={steps}
          selectedId={selectedStep}
          onSelect={setChosenStep}
        />
      </DetailBodyTemplate.Section>

      <DetailBodyTemplate.Section>
        <ValuesPanel
          title="Parameters Given for This Run"
          values={Object.entries(parseParams(run.params_json))}
        />
      </DetailBodyTemplate.Section>

      <DetailBodyTemplate.Section>
        <MetricsPanel runId={id!} live={runLive} definitions={run?.metric_definitions} />
      </DetailBodyTemplate.Section>

      <DetailBodyTemplate.Section>
        <ArtifactPanel projectId={projectId} run={run} artifacts={allArtifacts} />
      </DetailBodyTemplate.Section>

      <DetailBodyTemplate.Section>
        <MLflowRunLinks runId={id!} />
      </DetailBodyTemplate.Section>

      <DetailBodyTemplate.Section>
        {logStep && !run.deletion && <StepLog key={logStep.step_name} projectId={projectId} runId={id!} step={logStep} />}
      </DetailBodyTemplate.Section>
    </DetailBodyTemplate>

    <RunActionConfirmDialog
      runId={run.id}
      confirmation={confirmation}
      cancelling={cancellingRun}
      onConfirmCancel={() => cancelRun(run.id)}
    />
    </>
  )
}
