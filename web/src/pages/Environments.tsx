import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { EnvironmentDialog } from '../components/EnvironmentDialog'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { ProjectIcon } from '../components/ProjectIcon'
import { Empty, ErrorBox, Loading } from '../components/State'
import type { Environment } from '../types'
import type { ProjectRef } from './Pipelines'

/** True when the person administers the project: they may change what it holds. */
export function administers(me: { admin: boolean; projects: { namespace: string; name: string; permissions: string[] }[] } | undefined, namespace: string, project: string) {
  return Boolean(me?.admin || me?.projects.some((p) => p.namespace === namespace && p.name === project && p.permissions.includes('admin')))
}

export function Environments({ project }: { project?: ProjectRef } = {}) {
  const { t } = useTranslation()
  const q = useQuery({ queryKey: ['environments'], queryFn: api.environments, refetchInterval: 15_000 })
  const pipelines = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const [editing, setEditing] = useState<Environment | 'new' | null>(null)
  const mayCreate = project ? administers(me.data, project.namespace, project.name) : Boolean(me.data?.admin || me.data?.projects.some((p) => p.permissions.includes('admin')))
  const list = (q.data ?? []).filter((e) => !project || (e.metadata.namespace === project.namespace && e.spec.project === project.name))

  const usedBy = (e: Environment) =>
    (pipelines.data ?? []).filter((p) => p.metadata.namespace === e.metadata.namespace && p.spec.stages.some((s) => s.environment === e.metadata.name)).length

  return (
    <Page
      bare={Boolean(project)} eyebrow={t('nav.fleet')} title={t('envs.title')}
      actions={mayCreate && <button className="btn btn--primary" onClick={() => setEditing('new')}><Icon name="plus" size={16} />{t('envs.new')}</button>}
    >
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data && list.length === 0 && (
        <div className="panel"><Empty title={t('envs.noneYet')}>{t(mayCreate ? 'envs.noneYetHint' : 'envs.noneYetAsk')}</Empty></div>
      )}
      <div className="cards cards--wide">
        {list.map((e) => (
          <article key={`${e.metadata.namespace}/${e.metadata.name}`} className="panel cluster">
            <div className="cluster__top">
              <div className="repo__id">
                <h2 className="cluster__name">{e.metadata.name}</h2>
                <div className="cluster__id mono repo__url">{e.spec.cluster ?? '–'}{e.spec.namespace ? ` / ${e.spec.namespace}` : ''}</div>
              </div>
              <ProjectIcon name={e.spec.project} size={30} />
            </div>
            <dl className="facts">
              <div className="fact"><dt>{t('envs.project')}</dt><dd>{e.spec.project}</dd></div>
              <div className="fact"><dt>{t('envs.cluster')}</dt><dd>{e.spec.cluster ?? '–'}</dd></div>
              <div className="fact"><dt>{t('envs.namespace')}</dt><dd>{e.spec.namespace || '–'}</dd></div>
              <div className="fact"><dt>{t('nav.pipelines')}</dt><dd>{usedBy(e)}</dd></div>
            </dl>
            {administers(me.data, e.metadata.namespace, e.spec.project) && (
              <div className="repo__actions">
                <button className="btn btn--small" onClick={() => setEditing(e)}><Icon name="edit" size={14} />{t('common.edit')}</button>
              </div>
            )}
          </article>
        ))}
      </div>
      {editing && <EnvironmentDialog environment={editing === 'new' ? undefined : editing} project={project ? `${project.namespace}/${project.name}` : undefined} onClose={() => setEditing(null)} />}
    </Page>
  )
}
