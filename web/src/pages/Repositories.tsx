import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { RepositoryDialog } from '../components/RepositoryDialog'
import { Empty, ErrorBox, Loading } from '../components/State'
import { ago } from '../format'
import type { RepositoryRef } from '../types'
import type { ProjectRef } from './Pipelines'

export function Repositories({ project }: { project?: ProjectRef } = {}) {
  const { t, i18n } = useTranslation()
  const q = useQuery({ queryKey: ['repositories'], queryFn: api.repositories, refetchInterval: 15_000 })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, enabled: Boolean(project) })
  // Inside a project: only the repositories it may use.
  const allowed = project ? projects.data?.find((x) => x.metadata.namespace === project.namespace && x.metadata.name === project.name)?.spec.sourceRepositories : undefined
  const all = project ? (q.data ?? []).filter((r) => r.namespace === project.namespace && (allowed ?? []).some((a) => a === '*' || a === r.name)) : (q.data ?? [])
  const [editing, setEditing] = useState<RepositoryRef | 'new' | null>(null)
  // Only administrators of the hub change repositories: the others see where applications can come from.
  const admin = Boolean(me.data?.admin)

  return (
    <Page
      bare={Boolean(project)} eyebrow={t('nav.fleet')} title={t('repos.title')}
      actions={admin && <button className="btn btn--primary" onClick={() => setEditing('new')}><Icon name="plus" size={16} />{t('repos.new')}</button>}
    >
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {project && <p className="muted">{t((allowed ?? []).includes('*') ? 'projects.reposAll' : 'projects.reposHint')}</p>}
      {q.data && all.length === 0 && (
        <div className="panel"><Empty title={t(project ? 'projects.reposNone' : 'repos.noneYet')}>{t(admin ? 'repos.noneYetHint' : 'repos.noneYetAsk')}</Empty></div>
      )}
      <div className="cards cards--wide">
        {all.map((r) => {
          const state = r.ready === 'True' ? 'on' : 'off'
          const label = r.ready === 'True' ? t('repos.reachable') : r.ready === 'False' ? t('repos.unreachable') : t('repos.notChecked')
          return (
            <article key={`${r.namespace}/${r.name}`} className="panel cluster">
              <div className="cluster__top">
                <div className="repo__id">
                  <h2 className="cluster__name">{r.name}</h2>
                  <div className="cluster__id mono repo__url" title={r.url}>{r.url}</div>
                </div>
                <span className={`beacon beacon--${state}`}>
                  <span className="beacon__dot" aria-hidden="true" />
                  {label}
                </span>
              </div>
              {r.ready === 'False' && r.message && <p className="repo__error" role="status">{r.message}</p>}
              <dl className="facts">
                <div className="fact"><dt>{t('repos.host')}</dt><dd>{r.provider === 'github' ? 'GitHub' : r.provider === 'gitlab' ? 'GitLab' : '–'}</dd></div>
                <div className="fact"><dt>{t('repos.credentials')}</dt><dd>{r.hasCredentials ? t('repos.yes') : t('repos.no')}</dd></div>
                <div className="fact"><dt>{t('repos.lastCheck')}</dt><dd>{ago(r.lastCheck, i18n.language)}</dd></div>
                <div className="fact"><dt>{t('nav.applications')}</dt><dd>{r.applications}</dd></div>
              </dl>
              {admin && (
                <div className="repo__actions">
                  <button className="btn btn--small" onClick={() => setEditing(r)}><Icon name="edit" size={14} />{t('common.edit')}</button>
                </div>
              )}
            </article>
          )
        })}
      </div>
      {editing && <RepositoryDialog repository={editing === 'new' ? undefined : editing} namespace={me.data?.hubNamespace} onClose={() => setEditing(null)} />}
    </Page>
  )
}
