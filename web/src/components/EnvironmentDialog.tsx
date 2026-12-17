import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { manageableProjects, projectKey, projectNamespace, withCurrent } from '../manageable'
import type { Environment } from '../types'
import { Dialog } from './Dialog'
import { Icon } from './Icon'
import { SelectInput } from './SelectInput'
import { useToast } from './Toast'

interface Props {
  /** The environment being edited; without it the dialog creates one. */
  environment?: Environment
  /** The project to start with, as "namespace/name", when creating. */
  project?: string
  onClose: () => void
  /** Called with what was created or saved, before the dialog closes. */
  onSaved?: (saved: Environment) => void
}

const IN_CLUSTER = 'in-cluster'

/** Creates an environment, or changes where it deploys and which directory of the repository it uses. */
export function EnvironmentDialog({ environment, project: initialProject, onClose, onSaved }: Props) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const spec = environment?.spec
  const editing = environment !== undefined

  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const clusters = useQuery({ queryKey: ['clusters'], queryFn: api.clusters })

  const [name, setName] = useState(environment?.metadata.name ?? '')
  const [projectChoice, setProjectChoice] = useState(environment ? (spec?.project ?? '') : (initialProject ?? ''))
  const [cluster, setCluster] = useState(spec?.cluster ?? '')
  const [namespace, setNamespace] = useState(spec?.namespace ?? '')
  const [confirmDelete, setConfirmDelete] = useState(false)

  const manageable = manageableProjects(projects.data, me.data)
  const chosen = projectChoice || (manageable.length === 1 ? projectKey(manageable[0]) : '')
  const project = (projects.data ?? []).find((p) => projectKey(p) === chosen)

  // The project says which clusters its environments may use.
  const clusterOptions = withCurrent(
    [...new Set([IN_CLUSTER, ...(clusters.data ?? []).filter((c) => c.metadata.namespace === project?.metadata.namespace).map((c) => c.metadata.name)])]
      .filter((c) => (project?.spec.destinations ?? []).some((d) => d.cluster === '*' || d.cluster === c)),
    spec?.cluster,
  )
  const clusterValue = clusterOptions.includes(cluster) ? cluster : (clusterOptions[0] ?? '')

  const body = () => ({
    spec: { project: project?.metadata.name ?? '', cluster: clusterValue, namespace: namespace.trim() || undefined },
    resourceVersion: environment?.metadata.resourceVersion,
  })
  const done = (message: string) => {
    void qc.invalidateQueries({ queryKey: ['environments'] })
    toast(message)
    onClose()
  }
  const save = useMutation({
    mutationFn: () => environment
      ? api.updateEnvironment(environment.metadata.namespace, environment.metadata.name, body())
      : api.createEnvironment(projectNamespace(me.data, project?.metadata.name ?? ''), { ...body(), name: name.trim() }),
    onSuccess: (saved) => {
      onSaved?.(saved)
      done(t(editing ? 'envs.saved' : 'envs.created', { name: saved.metadata.name }))
    },
  })
  const remove = useMutation({
    mutationFn: () => api.deleteEnvironment(environment!.metadata.namespace, environment!.metadata.name),
    onSuccess: () => done(t('envs.deleted', { name: environment!.metadata.name })),
  })

  if (confirmDelete && environment) {
    return (
      <Dialog
        title={t('envs.deleteTitle', { name: environment.metadata.name })} onClose={() => setConfirmDelete(false)}
        onSubmit={() => remove.mutate()} submitLabel={t('common.delete')} danger busy={remove.isPending} error={remove.error}
      >
        <p className="muted">{t('envs.deleteText')}</p>
      </Dialog>
    )
  }

  const noCluster = Boolean(project) && clusterOptions.length === 0
  return (
    <Dialog
      busy={save.isPending} error={save.error} onClose={onClose} onSubmit={() => save.mutate()}
      title={environment ? t('envs.editTitle', { name: environment.metadata.name }) : t('envs.newTitle')}
      submitLabel={environment ? t('common.save') : t('envs.create')}
      extra={environment && (
        <button type="button" className="btn btn--small" onClick={() => setConfirmDelete(true)}><Icon name="trash" size={15} />{t('envs.delete')}</button>
      )}
    >
      {!editing && (
        <label className="field">
          <span>{t('envs.name')}</span>
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={63} pattern="[a-z0-9]([\-a-z0-9]*[a-z0-9])?" autoCapitalize="none" spellCheck={false} />
          <small className="muted">{t('envs.nameHint')}</small>
        </label>
      )}
      <div className="field">
        <span>{t('envs.project')}</span>
        <SelectInput
          label={t('envs.project')} value={chosen} onChange={setProjectChoice} required disabled={editing}
          placeholder={t('envs.chooseProject')} icon={<Icon name="folder" size={15} />}
          options={manageable.map((p) => ({ value: projectKey(p), label: p.metadata.name }))}
        />
        {!editing && manageable.length === 0 && !projects.isLoading && <small className="muted">{t('envs.noProject')}</small>}
      </div>
      <div className="fields fields--2">
        <div className="field">
          <span>{t('envs.cluster')}</span>
          <SelectInput
            label={t('envs.cluster')} value={clusterValue} onChange={setCluster} required disabled={!project}
            placeholder={t('envs.chooseCluster')} options={clusterOptions.map((c) => ({ value: c, label: c }))}
          />
          {noCluster && <small className="muted">{t('envs.noCluster')}</small>}
        </div>
        <label className="field">
          <span>{t('envs.namespace')}</span>
          <input value={namespace} onChange={(e) => setNamespace(e.target.value)} maxLength={63} autoCapitalize="none" spellCheck={false} placeholder="shop-dev" />
          <small className="muted">{t('envs.namespaceHint')}</small>
        </label>
      </div>
    </Dialog>
  )
}
