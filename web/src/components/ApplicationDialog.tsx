import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import { api } from '../api'
import { projectNamespace } from '../manageable'
import type { Application } from '../types'
import { ChipsInput } from './ChipsInput'
import { Dialog } from './Dialog'
import { Icon } from './Icon'
import { ProjectDialog } from './ProjectDialog'
import { RepositoryDialog } from './RepositoryDialog'
import { SelectInput } from './SelectInput'
import { useToast } from './Toast'
import { useAllowRepository } from './useAllowRepository'

interface Props {
  /** The application being edited; without it the dialog creates one. */
  application?: Application
  onClose: () => void
}

type Render = '' | 'Directory' | 'Kustomize' | 'Helm'
const IN_CLUSTER = 'in-cluster'
/** The choice of "where to deploy" that is not an environment: a cluster and a namespace. */
const OTHER = '\u0000other'

const allows = (allowed: string[] | undefined, value: string) => (allowed ?? []).includes('*') || (allowed ?? []).includes(value)

/** Adds the current value to the choices, so that opening the form never changes it by itself. */
const withCurrent = (options: string[], current: string | undefined) => (current && !options.includes(current) ? [current, ...options] : options)

/** Creates an application, or changes where it comes from, where it goes and how it syncs. */
export function ApplicationDialog({ application, onClose }: Props) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const navigate = useNavigate()
  const spec = application?.spec
  const editing = application !== undefined

  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const repositories = useQuery({ queryKey: ['repositories'], queryFn: api.repositories })
  const clusters = useQuery({ queryKey: ['clusters'], queryFn: api.clusters })
  const environments = useQuery({ queryKey: ['environments'], queryFn: api.environments })

  const [name, setName] = useState(application?.metadata.name ?? '')
  const [projectKey, setProjectKey] = useState(application ? (spec?.project ?? '') : '')
  const [repository, setRepository] = useState(spec?.source.repository ?? '')
  const [path, setPath] = useState(spec?.source.path ?? '')
  // How the manifests are made. Empty looks at the folder: kustomization.yaml is Kustomize, Chart.yaml is Helm.
  const [render, setRender] = useState<Render>(spec?.source.type ?? (spec?.source.helm ? 'Helm' : ''))
  const [release, setRelease] = useState(spec?.source.helm?.releaseName ?? '')
  const [valueFiles, setValueFiles] = useState<string[]>(spec?.source.helm?.valueFiles ?? [])
  const [revision, setRevision] = useState(spec?.source.targetRevision ?? '')
  const [target, setTarget] = useState(application ? (spec?.environment ?? OTHER) : '')
  const [cluster, setCluster] = useState(spec?.destination.cluster ?? '')
  const [namespace, setNamespace] = useState(spec?.destination.namespace ?? '')
  const [automated, setAutomated] = useState(Boolean(spec?.syncPolicy?.automated))
  const [prune, setPrune] = useState(spec?.syncPolicy?.automated?.prune ?? false)
  const [selfHeal, setSelfHeal] = useState(spec?.syncPolicy?.automated?.selfHeal ?? false)
  const [createNamespace, setCreateNamespace] = useState(spec?.syncPolicy?.createNamespace ?? false)
  const [deletion, setDeletion] = useState<'Orphan' | 'Delete'>(spec?.deletionPolicy ?? 'Orphan')
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [creating, setCreating] = useState<'project' | 'repository' | null>(null)
  const allowRepository = useAllowRepository()

  const manageable = (projects.data ?? []).filter((p) =>
    me.data?.admin || me.data?.projects.some((m) => m.name === p.metadata.name && m.permissions.includes('admin')))
  const key = (p: { metadata: { name: string } }) => p.metadata.name
  const chosen = projectKey || (manageable.length === 1 ? key(manageable[0]) : '')
  const project = (projects.data ?? []).find((p) => key(p) === chosen)

  // The project says which repositories and clusters its applications may use.
  const repoOptions = withCurrent(
    (repositories.data ?? []).filter((r) => r.namespace === project?.metadata.namespace && allows(project?.spec.sourceRepositories, r.name)).map((r) => r.name),
    spec?.source.repository,
  )
  const clusterOptions = withCurrent(
    // The cluster the hub runs in is always there, with no Cluster object to list.
    [...new Set([IN_CLUSTER, ...(clusters.data ?? []).filter((c) => c.metadata.namespace === project?.metadata.namespace).map((c) => c.metadata.name)])]
      .filter((c) => (project?.spec.destinations ?? []).some((d) => d.cluster === '*' || d.cluster === c)),
    spec?.destination.cluster,
  )
  // Where to deploy: an environment of the project, which already says the cluster and the namespace.
  const envOptions = withCurrent(
    (environments.data ?? []).filter((e) => e.spec.project === project?.metadata.name).map((e) => e.metadata.name),
    spec?.environment,
  )
  const targetValue = target === OTHER || envOptions.includes(target) ? target : (envOptions[0] ?? OTHER)
  const chosenEnv = (environments.data ?? []).find((e) => e.spec.project === project?.metadata.name && e.metadata.name === targetValue)
  const byEnvironment = targetValue !== OTHER
  const repoValue = repoOptions.includes(repository) ? repository : (repoOptions[0] ?? '')
  const clusterValue = clusterOptions.includes(cluster) ? cluster : (clusterOptions[0] ?? '')

  const buildSpec = (): Application['spec'] => ({
    // What this form does not edit (the renderer, Helm options) stays as it is.
    ...spec,
    project: project?.metadata.name ?? '',
    source: {
      ...spec?.source, repository: repoValue, path: path.trim() || undefined, targetRevision: revision.trim() || undefined,
      type: render || undefined,
      // Helm options only mean something to Helm.
      helm: render === 'Helm' && (release.trim() || valueFiles.length > 0) ? { releaseName: release.trim() || undefined, valueFiles: valueFiles.length > 0 ? valueFiles : undefined } : undefined,
    },
    // The hub fills the destination from the environment, and keeps it in line when the environment changes.
    environment: byEnvironment ? targetValue : undefined,
    destination: byEnvironment
      ? { cluster: chosenEnv?.spec.cluster ?? spec?.destination.cluster ?? '', namespace: chosenEnv?.spec.namespace || undefined }
      : { cluster: clusterValue, namespace: namespace.trim() || undefined },
    deletionPolicy: deletion,
    syncPolicy: automated || createNamespace
      ? { automated: automated ? { prune, selfHeal } : undefined, createNamespace: createNamespace || undefined }
      : undefined,
  })

  const done = (message: string) => {
    void qc.invalidateQueries({ queryKey: ['applications'] })
    void qc.invalidateQueries({ queryKey: ['application'] })
    toast(message)
    onClose()
  }
  const save = useMutation({
    mutationFn: () => application
      ? api.updateApplication(application.metadata.namespace, application.metadata.name, buildSpec(), application.metadata.resourceVersion)
      : api.createApplication(projectNamespace(me.data, project?.metadata.name ?? ''), name.trim(), buildSpec()),
    onSuccess: (saved) => {
      if (application) return done(t('apps.form.saved', { name: application.metadata.name }))
      done(t('apps.form.created', { name: saved.metadata.name }))
      navigate(`/applications/${saved.metadata.namespace}/${saved.metadata.name}`)
    },
  })
  const remove = useMutation({
    mutationFn: () => api.deleteApplication(application!.metadata.namespace, application!.metadata.name),
    onSuccess: () => { done(t('apps.form.deleted', { name: application!.metadata.name })); navigate('/applications') },
  })

  if (confirmDelete && application) {
    return (
      <Dialog
        title={t('apps.form.deleteTitle', { name: application.metadata.name })} onClose={() => setConfirmDelete(false)}
        onSubmit={() => remove.mutate()} submitLabel={t('common.delete')} danger busy={remove.isPending} error={remove.error}
      >
        <p className="muted">{t(deletion === 'Delete' ? 'apps.form.deleteTextRemove' : 'apps.form.deleteTextKeep')}</p>
      </Dialog>
    )
  }

  const noProject = !editing && !project
  const noRepo = Boolean(project) && repoOptions.length === 0
  const noCluster = Boolean(project) && !byEnvironment && clusterOptions.length === 0

  return (
    <>
    <Dialog
      wide busy={save.isPending} error={save.error} onClose={onClose} onSubmit={() => save.mutate()}
      title={application ? t('apps.form.editTitle', { name: application.metadata.name }) : t('apps.form.newTitle')}
      submitLabel={application ? t('common.save') : t('apps.form.create')}
      extra={application && (
        <button type="button" className="btn btn--small" onClick={() => setConfirmDelete(true)}><Icon name="trash" size={15} />{t('apps.form.delete')}</button>
      )}
    >
      {!editing && (
        <label className="field">
          <span>{t('apps.form.name')}</span>
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={63} pattern="[a-z0-9]([\-a-z0-9]*[a-z0-9])?" autoCapitalize="none" spellCheck={false} />
          <small className="muted">{t('apps.form.nameHint')}</small>
        </label>
      )}
      <div className="field">
        <span>{t('apps.form.project')}</span>
        <SelectInput
          label={t('apps.form.project')} value={chosen} onChange={setProjectKey} required disabled={editing}
          placeholder={t('apps.form.chooseProject')}
          options={(editing ? [{ metadata: { name: spec?.project ?? '' } }] : manageable).map((p) => ({ value: key(p), label: p.metadata.name }))}
        />
        {editing && <small className="muted">{t('apps.form.projectLocked')}</small>}
        {!editing && me.data?.admin && (
          <button type="button" className="btn btn--small addbtn" onClick={() => setCreating('project')}>
            <Icon name="plus" size={14} />{t('projects.newTitle')}
          </button>
        )}
      </div>

      <div className="fields fields--2">
        <div className="field">
          <span>{t('apps.form.repository')}</span>
          <SelectInput
            label={t('apps.form.repository')} value={repoValue} onChange={setRepository} required disabled={noProject || noRepo}
            options={repoOptions.map((r) => ({ value: r, label: r }))} placeholder="–"
          />
          {noRepo && <small className="muted">{t('apps.form.noRepositories')}</small>}
          {me.data?.admin && project && (
            <button type="button" className="btn btn--small addbtn" onClick={() => setCreating('repository')}>
              <Icon name="plus" size={14} />{t('repos.newTitle')}
            </button>
          )}
        </div>
        <label className="field">
          <span>{t('apps.form.revision')}</span>
          <input value={revision} onChange={(e) => setRevision(e.target.value)} placeholder="HEAD" spellCheck={false} autoCapitalize="none" />
          <small className="muted">{t('apps.form.revisionHint')}</small>
        </label>
      </div>
      <label className="field">
        <span>{t('apps.form.path')}</span>
        <input value={path} onChange={(e) => setPath(e.target.value)} placeholder="." spellCheck={false} autoCapitalize="none" />
        <small className="muted">{t('apps.form.pathHint')}</small>
      </label>

      <div className="field">
        <span>{t('apps.form.render')}</span>
        <SelectInput
          label={t('apps.form.render')} value={render} onChange={(v) => setRender(v as Render)}
          options={(['', 'Directory', 'Kustomize', 'Helm'] as const).map((r) => ({ value: r, label: t(`apps.form.render${r || 'Auto'}`) }))}
        />
        <small className="muted">{t(`apps.form.render${render || 'Auto'}Hint`)}</small>
      </div>
      {render === 'Helm' && (
        <div className="fields fields--2">
          <div className="field">
            <span>{t('apps.form.helmValues')}</span>
            <ChipsInput value={valueFiles} onChange={setValueFiles} label={t('apps.form.helmValues')} placeholder="values-dev.yaml" suggestions={['values.yaml']} />
            <small className="muted">{t('apps.form.helmValuesHint')}</small>
          </div>
          <label className="field">
            <span>{t('apps.form.helmRelease')}</span>
            <input value={release} onChange={(e) => setRelease(e.target.value)} maxLength={53} spellCheck={false} autoCapitalize="none" pattern="[a-z0-9]([\-a-z0-9]*[a-z0-9])?" />
            <small className="muted">{t('apps.form.helmReleaseHint')}</small>
          </label>
        </div>
      )}

      <div className="field">
        <span>{t('apps.form.target')}</span>
        <SelectInput
          label={t('apps.form.target')} value={targetValue} onChange={setTarget} required disabled={noProject}
          options={[...envOptions.map((e) => ({ value: e, label: e })), { value: OTHER, label: t('apps.form.targetOther') }]}
        />
        <small className="muted">
          {byEnvironment
            ? t('apps.form.targetHint', { cluster: chosenEnv?.spec.cluster ?? spec?.destination.cluster ?? '–', namespace: chosenEnv?.spec.namespace || spec?.destination.namespace || t('apps.form.targetAllNamespaces') })
            : t(envOptions.length === 0 && Boolean(project) ? 'apps.form.targetNone' : 'apps.form.targetOtherHint')}
        </small>
      </div>

      {!byEnvironment && (
      <div className="fields fields--2">
        <div className="field">
          <span>{t('apps.form.cluster')}</span>
          <SelectInput
            label={t('apps.form.cluster')} value={clusterValue} onChange={setCluster} required disabled={noProject || noCluster}
            options={clusterOptions.map((c) => ({ value: c, label: c }))} placeholder="–"
          />
          {noCluster && <small className="muted">{t('apps.form.noClusters')}</small>}
        </div>
        <label className="field">
          <span>{t('apps.form.namespace')}</span>
          <input value={namespace} onChange={(e) => setNamespace(e.target.value)} maxLength={63} spellCheck={false} autoCapitalize="none" pattern="[a-z0-9]([\-a-z0-9]*[a-z0-9])?" />
          <small className="muted">{t('apps.form.namespaceHint')}</small>
        </label>
      </div>
      )}

      <fieldset className="field field--group">
        <legend>{t('apps.form.sync')}</legend>
        <label className="check">
          <input type="radio" name="sync" checked={!automated} onChange={() => setAutomated(false)} />
          <span>{t('apps.form.syncManual')}<small className="muted"> {t('apps.form.syncManualHint')}</small></span>
        </label>
        <label className="check">
          <input type="radio" name="sync" checked={automated} onChange={() => setAutomated(true)} />
          <span>{t('apps.form.syncAutomated')}<small className="muted"> {t('apps.form.syncAutomatedHint')}</small></span>
        </label>
        {automated && (
          <div className="indent">
            <label className="check"><input type="checkbox" checked={prune} onChange={(e) => setPrune(e.target.checked)} /><span>{t('apps.form.prune')}</span></label>
            <label className="check"><input type="checkbox" checked={selfHeal} onChange={(e) => setSelfHeal(e.target.checked)} /><span>{t('apps.form.selfHeal')}</span></label>
          </div>
        )}
        <label className="check"><input type="checkbox" checked={createNamespace} onChange={(e) => setCreateNamespace(e.target.checked)} /><span>{t('apps.form.createNamespace')}</span></label>
      </fieldset>

      <div className="field">
        <span>{t('apps.form.deletion')}</span>
        <SelectInput
          label={t('apps.form.deletion')} value={deletion} onChange={(v) => setDeletion(v as 'Orphan' | 'Delete')} up
          options={[{ value: 'Orphan', label: t('apps.form.deletionKeep') }, { value: 'Delete', label: t('apps.form.deletionRemove') }]}
        />
      </div>
    </Dialog>
    {creating === 'project' && (
      <ProjectDialog
        hubAdmin namespace={me.data?.hubNamespace} onClose={() => setCreating(null)}
        onCreated={(p) => setProjectKey(p.metadata.name)}
      />
    )}
    {creating === 'repository' && (
      <RepositoryDialog
        namespace={project?.metadata.namespace} onClose={() => setCreating(null)}
        onCreated={(r) => { setRepository(r.name); allowRepository(project, r.name) }}
      />
    )}
    </>
  )
}
