import { useMemo } from 'react'
import { DataBodyTemplate, PageTopBar } from '@loykin/designkit'
import { PipelineSourceSetup } from '@/features/pipelines/components/editor/PipelineSourceSetup'
import { TemplateEditor } from '@/features/pipelines/components/editor/TemplateEditor'
import { buildPipelineDraftYaml, defaultPipelineDraft } from '@/features/pipelines/editor'
import { environmentDefaults, type SourceKind } from '@/features/pipelines/editorModel'
import { usePipeline } from '@/features/pipelines/hooks'
import { useNotebooks, useNotebookVolumes } from '@/features/notebooks/hooks'
import { useProjectId } from '@/features/projects/context'
import { useProjectSystemSettings } from '@/features/system/hooks'
import { createCopy } from '@/lib/copy'
import { useNavigate, useSearchParams } from '@/lib/router'
import { PageCrumbs } from '@/shared/components/PageCrumbs'
import { PageState } from '@/shared/components/PageState'

/** The URL says what is edited: a new template's source, or `from_version`. */
export default function PipelineEditorPage() {
  const [searchParams] = useSearchParams()
  const fromVersion = searchParams.get('from_version')
  return fromVersion ? <NewVersion key={fromVersion} id={fromVersion} /> : <NewTemplate />
}

/** Opens a stored version's text exactly as stored. */
function NewVersion({ id }: { id: string }) {
  const query = usePipeline(id)
  const serverRuntime = useProjectSystemSettings().data?.runtime?.type ?? ''
  const template = query.data
  if (!template) {
    return <PageState query={query} noun="template version" topBar={<PageTopBar left={<PageCrumbs items={['New Version']} />} />} />
  }
  return (
    <TemplateEditor
      title="New Version"
      initialYaml={template.yaml}
      volumeId={template.volume_id ?? ''}
      serverRuntime={serverRuntime}
    />
  )
}

function NewTemplate() {
  const copy = createCopy('Template')
  const navigate = useNavigate()
  const projectId = useProjectId()
  const [searchParams, setSearchParams] = useSearchParams()
  const { data: volumes = [] } = useNotebookVolumes()
  const settingsQuery = useProjectSystemSettings()
  const notebooksQuery = useNotebooks()

  const param = (key: string) => searchParams.get(key) ?? ''
  const sourceParam = param('source')
  // Starts at the one source every project has.
  const sourceKind: SourceKind = sourceParam === 'git' || sourceParam === 'notebook-volume' ? sourceParam : 'none'
  const name = searchParams.get('name') ?? defaultPipelineDraft().name
  const volumeId = sourceKind === 'notebook-volume' ? param('volume') : ''
  const repo = param('repo')
  const branch = param('branch')
  const credentialRef = param('credential')
  const setupDone = sourceParam === 'none' || (sourceKind === 'git' ? !!repo : !!volumeId)

  const source = useMemo(
    () => sourceKind === 'git' ? { type: 'git' as const, repo, branch, credentialRef } : undefined,
    [sourceKind, repo, branch, credentialRef],
  )

  if (!setupDone) {
    return (
      <DataBodyTemplate
        topBar={<PageTopBar left={<PageCrumbs items={[copy.crumb]} />} />}
        title={copy.title}
        description="A pipeline uses exactly one source workspace. Lock it in before you start editing."
      >
        <DataBodyTemplate.Group layout="stacked">
          <PipelineSourceSetup
            initial={{ name, sourceKind, volumeId, credential: credentialRef, repo, branch }}
            volumes={volumes}
            onStart={params => setSearchParams(params, { replace: true })}
            onCancel={() => navigate(`/projects/${projectId}/pipelines`)}
          />
        </DataBodyTemplate.Group>
      </DataBodyTemplate>
    )
  }

  // A new template starts from what the installation and the source notebook
  // say about its environment (environmentDefaults), so both load first.
  if (settingsQuery.isLoading || notebooksQuery.isLoading) {
    return <PageState query={{ isLoading: true, error: null }} noun="template" topBar={<PageTopBar left={<PageCrumbs items={[copy.crumb]} />} />} />
  }
  const runtime = settingsQuery.data?.runtime
  const image = (volumeId && notebooksQuery.data?.find(nb => nb.volume_id === volumeId)?.image) || ''
  const blank = { ...defaultPipelineDraft(), name }
  const defaults = runtime ? environmentDefaults(blank.defaults, runtime.type, image, runtime.namespaces ?? []) : blank.defaults
  return (
    <TemplateEditor
      title={copy.title}
      initialYaml={buildPipelineDraftYaml({ ...blank, defaults })}
      volumeId={volumeId}
      source={source}
      serverRuntime={runtime?.type ?? ''}
    />
  )
}
