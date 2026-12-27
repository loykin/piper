import { useState } from 'react'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@loykin/designkit'
import { LogViewer } from '@/features/log-viewer/components/LogViewer'
import { runLogsStreamURL } from '../api'
import type { Step } from '../types'

interface StepLogProps {
  projectId: string
  runId: string
  step: Step
}

/** The log of a step's current attempt; a step tried more than once offers the earlier ones. */
export function StepLog({ projectId, runId, step }: StepLogProps) {
  // null follows the current attempt, so a retry shows its own log.
  const [earlier, setEarlier] = useState<number | null>(null)
  const attempts = Array.from({ length: step.attempts }, (_, i) => step.attempts - i).map(n => ({
    value: String(n),
    label: n === step.attempts ? `Attempt ${n} (current)` : `Attempt ${n}`,
  }))
  return (
    <LogViewer
      title={step.step_name}
      streamURL={runLogsStreamURL(projectId, runId, step.step_name, earlier ?? undefined)}
      reloadKey={earlier ?? step.attempts}
      controls={step.attempts > 1 && (
        <Select
          items={attempts}
          value={String(earlier ?? step.attempts)}
          onValueChange={v => setEarlier(Number(v) === step.attempts ? null : Number(v))}
        >
          <SelectTrigger size="sm" className="h-7 text-xs" aria-label="Attempt"><SelectValue /></SelectTrigger>
          <SelectContent>
            {attempts.map(a => <SelectItem key={a.value} value={a.value}>{a.label}</SelectItem>)}
          </SelectContent>
        </Select>
      )}
    />
  )
}
