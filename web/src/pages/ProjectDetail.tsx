import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router-dom'
import { api } from '../api'
import { Badge } from '../components/Badge'
import { Page } from '../components/Page'
import { ProjectIcon } from '../components/ProjectIcon'
import { Empty, ErrorBox, Loading } from '../components/State'

export function ProjectDetail() {
  const { t } = useTranslation()
  const { namespace = '', name = '' } = useParams()
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const apps = useQuery({ queryKey: ['applications'], queryFn: api.applications, refetchInterval: 10_000 })
  const back = { to: '/projects', label: t('projects.title') }

  if (projects.isLoading) return <Page title={name} back={back}><Loading /></Page>
  if (projects.isError) return <Page title={name} back={back}><ErrorBox error={projects.error} /></Page>
  const p = projects.data?.find((x) => x.metadata.namespace === namespace && x.metadata.name === name)
  if (!p) return <Page title={name} back={back}><div className="panel"><Empty title={t('projects.notFound')} /></div></Page>
  const mine = (apps.data ?? []).filter((a) => a.metadata.namespace === namespace && a.spec.project === name)

  return (
    <Page eyebrow={t('projects.title')} title={name} back={back} actions={<ProjectIcon name={name} size={44} />}>
      {p.spec.description && <p className="lede">{p.spec.description}</p>}

      <section className="panel" aria-labelledby="pa-title">
        <div className="panel__head"><h2 className="panel__title" id="pa-title">{t('nav.applications')}</h2><span className="muted mono">{mine.length}</span></div>
        <ul className="recent">
          {mine.map((a) => (
            <li key={a.metadata.name}>
              <Link to={`/applications/${a.metadata.namespace}/${a.metadata.name}`} className="recent__item">
                <span><span className="recent__name">{a.metadata.name}</span><span className="recent__when"> · {a.spec.destination.cluster} / {a.spec.destination.namespace}</span></span>
                <span className="chips"><Badge status={a.status?.healthStatus ?? 'Unknown'} /><Badge status={a.status?.syncStatus ?? 'Unknown'} /></span>
              </Link>
            </li>
          ))}
          {mine.length === 0 && <li className="muted" style={{ padding: '0.75rem' }}>{t('common.none')}</li>}
        </ul>
      </section>

      <div className="split split--even">
        <section className="panel" aria-labelledby="pd-title">
          <div className="panel__head"><h2 className="panel__title" id="pd-title">{t('projects.destinations')}</h2></div>
          <div className="panel__body chips">
            {(p.spec.destinations ?? []).map((d) => <span key={`${d.cluster}/${d.namespace}`} className="tag">{d.cluster} / {d.namespace ?? '*'}</span>)}
            {(p.spec.destinations ?? []).length === 0 && <span className="muted">–</span>}
          </div>
        </section>
        <section className="panel" aria-labelledby="pr-title">
          <div className="panel__head"><h2 className="panel__title" id="pr-title">{t('projects.repositories')}</h2></div>
          <div className="panel__body chips">
            {(p.spec.sourceRepositories ?? []).map((r) => <span key={r} className="tag">{r}</span>)}
            {(p.spec.sourceRepositories ?? []).length === 0 && <span className="muted">–</span>}
          </div>
        </section>
      </div>
    </Page>
  )
}
