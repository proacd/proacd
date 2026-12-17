import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { api } from '../api'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { ProjectDialog } from '../components/ProjectDialog'
import { ProjectIcon } from '../components/ProjectIcon'
import { Empty, ErrorBox, Loading } from '../components/State'
import { countApps } from '../format'

export function Projects() {
  const { t } = useTranslation()
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, refetchInterval: 30_000 })
  const apps = useQuery({ queryKey: ['applications'], queryFn: api.applications, refetchInterval: 10_000 })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const [creating, setCreating] = useState(false)

  return (
    <Page
      eyebrow={t('nav.fleet')} title={t('projects.title')}
      actions={me.data?.admin && (
        <button className="btn btn--primary" onClick={() => setCreating(true)}><Icon name="plus" size={16} />{t('projects.new')}</button>
      )}
    >
      {projects.isLoading && <Loading />}
      {projects.isError && <ErrorBox error={projects.error} onRetry={() => void projects.refetch()} />}
      {projects.data?.length === 0 && (
        <div className="panel"><Empty title={t('projects.noneYet')}>{t('projects.noneYetHint')}</Empty></div>
      )}
      <div className="cards cards--wide">
        {projects.data?.map((p) => {
          const mine = (apps.data ?? []).filter((a) => a.metadata.namespace === p.metadata.namespace && a.spec.project === p.metadata.name)
          const c = countApps(mine)
          return (
            <article key={`${p.metadata.namespace}/${p.metadata.name}`} className="panel project">
              <div className="project__top">
                <ProjectIcon name={p.metadata.name} size={44} />
                <div className="project__id">
                  <Link className="project__name" to={`/projects/${p.metadata.namespace}/${p.metadata.name}`}>{p.metadata.name}</Link>
                  <p className="muted project__desc">{p.spec.description ?? t('projects.noDescription')}</p>
                </div>
              </div>
              <dl className="facts">
                <div className="fact"><dt>{t('nav.applications')}</dt><dd>{c.total}</dd></div>
                <div className="fact">
                  <dt>{t('projects.attention')}</dt>
                  <dd>{c.outOfSync + c.unhealthy === 0 ? '–' : `${c.outOfSync + c.unhealthy}`}</dd>
                </div>
                <div className="fact fact--wide">
                  <dt>{t('projects.destinations')}</dt>
                  <dd className="chips">
                    {(p.spec.destinations ?? []).map((d) => (
                      <span key={`${d.cluster}/${d.namespace}`} className="tag">{d.cluster} / {d.namespace ?? '*'}</span>
                    ))}
                    {(p.spec.destinations ?? []).length === 0 && '–'}
                  </dd>
                </div>
              </dl>
            </article>
          )
        })}
      </div>
      {creating && <ProjectDialog hubAdmin namespace={me.data?.hubNamespace} onClose={() => setCreating(false)} />}
    </Page>
  )
}
