import { projectApi, type ListQuery } from '@/lib/api'
import type { ExecutionPolicyChange, ExecutionPolicySetting, NotebookExecution, NotebookExecutionCells } from './types'

export interface ExecutionQuery extends ListQuery {
  /** The name of a notebook server. */
  notebook?: string
}

export async function listNotebookExecutions(projectId: string, query: ExecutionQuery) {
  return projectApi(projectId).getPaged<NotebookExecution>('/notebook-executions', query)
}

export function getNotebookExecution(projectId: string, id: string) {
  return projectApi(projectId).get<NotebookExecution>(`/notebook-executions/${encodeURIComponent(id)}`)
}

export function getNotebookExecutionCells(projectId: string, id: string) {
  return projectApi(projectId).get<NotebookExecutionCells>(`/notebook-executions/${encodeURIComponent(id)}/cells`)
}

export function getExecutionPolicy(projectId: string) {
  return projectApi(projectId).get<ExecutionPolicySetting>('/notebook-execution-policy')
}

export function updateExecutionPolicy(projectId: string, change: ExecutionPolicyChange) {
  return projectApi(projectId).put<void>('/notebook-execution-policy', change)
}

function executionPath(execution: NotebookExecution, action: string) {
  return `/notebook-executions/${encodeURIComponent(execution.id)}/${encodeURIComponent(action)}`
}

export function approveNotebookExecution(projectId: string, execution: NotebookExecution) {
  return projectApi(projectId).post<void>(executionPath(execution, 'approve'))
}

export function denyNotebookExecution(projectId: string, execution: NotebookExecution) {
  return projectApi(projectId).post<void>(executionPath(execution, 'deny'))
}

export function cancelNotebookExecution(projectId: string, execution: NotebookExecution) {
  return projectApi(projectId).post<void>(executionPath(execution, 'cancel'))
}
