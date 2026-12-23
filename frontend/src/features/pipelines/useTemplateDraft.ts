import { useCallback, useEffect, useState } from 'react'
import { draftFromYaml, editDraft } from './draft'
import {
  type PipelineDraft, type PipelineSourceDraft, type PipelineStepDraft, type PipelineTaskType,
} from './editor'
import { buildPositions, defaultTask, renameStep } from './editorModel'

type Position = { x: number; y: number }
type RowKind = 'params' | 'env' | 'inputs' | 'outputs' | 'deps'
type Row<K extends RowKind> = PipelineStepDraft[K][number]

/**
 * The template editor's one draft (draft.ts) plus canvas layout and
 * selection, with every change the YAML tab and Design make to it.
 */
export function useTemplateDraft(initialYaml: string, source: PipelineSourceDraft | undefined) {
  const [draft, setDraft] = useState(() => draftFromYaml(initialYaml, source))
  const tasks = draft.design.steps
  const [positions, setPositions] = useState<Record<string, Position>>(() => buildPositions(tasks))
  const [selected, setSelectedId] = useState('')
  const [editing, setEditingId] = useState<string | null>(null)
  // A YAML edit reads the tasks anew; what was selected or open is gone then.
  const selectedId = tasks.some(t => t.id === selected) ? selected : tasks[0]?.id ?? ''
  const editingId = tasks.some(t => t.id === editing) ? editing : null

  useEffect(() => {
    setPositions(prev => {
      const next = { ...prev }
      const known = new Set(tasks.map(t => t.id))
      for (const task of tasks) {
        if (!next[task.id]) next[task.id] = buildPositions(tasks)[task.id] ?? { x: 24, y: 24 }
      }
      for (const id of Object.keys(next)) {
        if (!known.has(id)) delete next[id]
      }
      return next
    })
  }, [tasks])

  function setYaml(yaml: string) {
    setDraft(current => draftFromYaml(yaml, source, current.design))
  }

  /** Applies a Design edit, which writes the text anew; returning the same model changes nothing. */
  const editDesign = useCallback((edit: (design: PipelineDraft) => PipelineDraft) => {
    setDraft(current => editDraft(current, edit(current.design)))
  }, [])

  function editSteps(edit: (steps: PipelineStepDraft[]) => PipelineStepDraft[]) {
    editDesign(design => {
      const steps = edit(design.steps)
      return steps === design.steps ? design : { ...design, steps }
    })
  }

  function editTask(index: number, edit: (task: PipelineStepDraft) => Partial<PipelineStepDraft>) {
    editSteps(current => current.map((task, i) => i === index ? { ...task, ...edit(task) } : task))
  }

  function updateTask(index: number, patch: Partial<PipelineStepDraft>) {
    editTask(index, () => patch)
  }

  function renameTask(index: number, name: string) {
    editSteps(current => renameStep(current, index, name))
  }

  function updateTaskDriver(index: number, patch: Partial<PipelineStepDraft['driver']>) {
    editTask(index, task => ({ driver: { ...task.driver, ...patch } }))
  }

  function addRow<K extends RowKind>(index: number, kind: K, row: Row<K>) {
    editTask(index, task => ({ [kind]: [...task[kind], row] }))
  }

  function updateRow<K extends RowKind>(index: number, kind: K, rowIndex: number, edit: (row: Row<K>) => Row<K>) {
    editTask(index, task => ({ [kind]: (task[kind] as Row<K>[]).map((row, i) => i === rowIndex ? edit(row) : row) }))
  }

  function removeRow(index: number, kind: RowKind, rowIndex: number) {
    editTask(index, task => ({ [kind]: (task[kind] as unknown[]).filter((_, i) => i !== rowIndex) }))
  }

  function addTask(type: PipelineTaskType = 'command', position?: { x: number; y: number }, runtime = '') {
    const created = defaultTask(type, tasks.length, runtime)
    editSteps(current => [...current, created])
    setSelectedId(created.id)
    if (position) setPositions(pos => ({ ...pos, [created.id]: position }))
  }

  function removeTask(index: number) {
    editSteps(current => current.filter((_, i) => i !== index).map(task => ({
      ...task,
      dependsOn: task.dependsOn.filter(dep => dep !== current[index].name),
    })))
  }

  function moveTask(index: number, delta: -1 | 1) {
    editSteps(current => {
      const target = index + delta
      if (target < 0 || target >= current.length) return current
      const next = [...current]
      const [item] = next.splice(index, 1)
      next.splice(target, 0, item)
      return next
    })
  }

  function connectTasks(sourceId: string, targetId: string) {
    setSelectedId(targetId)
    editSteps(current => {
      const source = current.find(task => task.id === sourceId)
      const target = current.find(task => task.id === targetId)
      if (!source || !target || source === target || target.dependsOn.includes(source.name)) return current
      return current.map(task => task === target ? { ...task, dependsOn: [...task.dependsOn, source.name] } : task)
    })
  }

  function disconnectTasks(sourceId: string, targetId: string) {
    editSteps(current => {
      const source = current.find(task => task.id === sourceId)
      return current.map(task => task.id !== targetId ? task : { ...task, dependsOn: task.dependsOn.filter(dep => dep !== source?.name) })
    })
  }

  return {
    draft, setYaml, editDesign,
    tasks, positions, setPositions, selectedId, setSelectedId, editingId, setEditingId,
    updateTask, renameTask, updateTaskDriver, addRow, updateRow, removeRow, addTask, removeTask, moveTask,
    connectTasks, disconnectTasks,
  }
}

export type TemplateDraftEditor = ReturnType<typeof useTemplateDraft>
