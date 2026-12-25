import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { FileBrowser } from '@/features/files/components/FileBrowser'
import { useProjectId } from '@/features/projects/context'
import { encodePath } from '@/lib/api'
import { useNavigate, useRouteParam } from '@/lib/router'
import { PageCrumbs } from '@/shared/components/PageCrumbs'

export default function FilesPage() {
  const projectId = useProjectId()
  const navigate = useNavigate()
  const folder = (useRouteParam('_splat') ?? '').replace(/\/+$/, '')
  const segments = folder ? folder.split('/') : []
  const linkTo = (path: string) => `/projects/${projectId}/files/${encodePath(path.replace(/\/$/, ''))}`

  return (
    <DataBodyTemplate
      topBar={<PageTopBar left={<PageCrumbs items={segments.map((label, i) => ({ label, to: linkTo(segments.slice(0, i + 1).join('/')) }))} />} />}
      title="Files"
      description="What this project keeps in the artifact store. Files a service, an active run or a template version uses cannot be deleted."
    >
      <DataBodyTemplate.Body>
        <FileBrowser key={`${projectId}/${folder}`} projectId={projectId} folder={folder} onOpenFolder={path => void navigate(linkTo(path))} />
      </DataBodyTemplate.Body>
    </DataBodyTemplate>
  )
}
