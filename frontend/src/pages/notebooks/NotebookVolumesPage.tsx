import { useMemo } from 'react'
import { useNavigate } from '@/lib/router'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { SidePanelProvider, useSidePanel } from '@loykin/side-panel'
import { getNotebookVolumeColumns } from '@/features/notebooks/columns'
import { useNotebookVolumes, usePurgeVolume } from '@/features/notebooks/hooks'
import type { NotebookVolume } from '@/features/notebooks/api'
import { NotebookVolumeDetailPanel } from '@/features/notebooks/components/NotebookVolumeDetailPanel'
import { useDeleteTarget } from '@/shared/hooks/useDeleteTarget'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { useProjectId } from '@/features/projects/context'
import { useCan } from '@/features/projects/access'
import { ConfirmDialog } from '@/shared/components/ConfirmDialog'
import { EmptyList, ResourceList } from '@/shared/components/ResourceList'
import { useListState } from '@/shared/hooks/useListState'

function NotebookVolumesPageInner() {
  const { open, close } = useSidePanel()
  const navigate = useNavigate()
  const projectId = useProjectId()
  const can = useCan()
  const list = useListState()
  const query = useNotebookVolumes(list.query)
  const { mutateAsync: purgeVolumeAsync, isPending: purging, variables: purgingId } = usePurgeVolume()
  const { target: purgeTarget, open: purgeOpen, error: purgeError, requestDelete: requestPurge, cancel: cancelPurge, confirm: confirmPurge } = useDeleteTarget<NotebookVolume>()

  const busy = purging ? (purgingId ?? null) : null

  const handlePurge = (vol: NotebookVolume) => requestPurge(vol)

  const handleAttach = (volId: string) => navigate(`/projects/${projectId}/notebooks/new?volume=${encodeURIComponent(volId)}`)

  const columns = useMemo(
    () => getNotebookVolumeColumns(busy, handleAttach, handlePurge, can),
    [busy, handlePurge, can],
  )

  return (
    <>
    <DataBodyTemplate topBar={<PageTopBar left={<PageCrumbs />} />}
      title="Notebook Volumes"
      description="Persistent storage for notebook servers. Volumes survive server deletion."
    >
      <DataBodyTemplate.Body>
        <ResourceList
          list={list}
          query={query}
          columns={columns}
          sorts={['label', 'id', 'status', 'created_at']}
          noun="volumes"
          empty={<EmptyList title="No volumes yet.">Volumes are created automatically when you launch a notebook server.</EmptyList>}
          onRowClick={volume => open(
            <NotebookVolumeDetailPanel id={volume.id} onAttach={handleAttach} onPurge={handlePurge} />,
            { size: 480 },
          )}
        />
      </DataBodyTemplate.Body>
    </DataBodyTemplate>

    <ConfirmDialog
      open={purgeOpen}
      onCancel={cancelPurge}
      verb="Purge"
      noun="volume"
      description={`"${purgeTarget?.label}" will permanently delete ${purgeTarget?.work_dir} and all its files. This cannot be undone.`}
      error={purgeError}
      pending={purging}
      onConfirm={() => void confirmPurge(async v => {
        await purgeVolumeAsync(v.id)
        void close()
      })}
    />
    </>
  )
}

export default function NotebookVolumesPage() {
  return (
    <SidePanelProvider defaultSize={480} defaultMinSize={380} defaultMaxSize={800}>
      <NotebookVolumesPageInner />
    </SidePanelProvider>
  )
}
