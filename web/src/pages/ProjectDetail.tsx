import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router-dom'
import { api } from '../api'
import { Badge } from '../components/Badge'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { ProjectDialog } from '../components/ProjectDialog'
import { ProjectIcon } from '../components/ProjectIcon'
import { Empty, ErrorBox, Loading } from '../components/State'

export function ProjectDetail() {
  const { t } = useTranslation()
  const { namespace = '', name = '' } = useParams()
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const apps = useQuery({ queryKey: ['applications'], queryFn: api.applications, refetchInterval: 10_000 })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const [editing, setEditing] = useState(false)
  const back = { to: '/projects', label: t('projects.title') }

  if (projects.isLoading) return <Page title={name} back={back}><Loading /></Page>
  if (projects.isError) return <Page title={name} back={back}><ErrorBox error={projects.error} /></Page>
  const p = projects.data?.find((x) => x.metadata.namespace === namespace && x.metadata.name === name)
  if (!p) return <Page title={name} back={back}><div className="panel"><Empty title={t('projects.notFound')} /></div></Page>
  const canEdit = me.data?.admin || me.data?.projects.some((x) => x.namespace === namespace && x.name === name && x.permissions.includes('admin'))
  const mine = (apps.data ?? []).filter((a) => a.metadata.namespace === namespace && a.spec.project === name)

  return (
    <Page eyebrow={t('projects.title')} title={name} back={back} actions={
      <>
        {canEdit && <button className="btn" onClick={() => setEditing(true)}><Icon name="edit" size={16} />{t('projects.edit')}</button>}
        <ProjectIcon name={name} size={44} />
      </>
    }>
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

      {canEdit && (
        <section className="panel list" aria-labelledby="roles-title">
          <div className="panel__head"><h2 className="panel__title" id="roles-title">{t('projects.rolesTitle')}</h2></div>
          {(p.spec.roles ?? []).length === 0 ? (
            <p className="muted users__hint">{t('projects.noRoles')}</p>
          ) : (
            <table>
              <thead>
                <tr>
                  <th scope="col">{t('users.role')}</th>
                  <th scope="col">{t('users.groups')}</th>
                  <th scope="col">{t('users.permissions')}</th>
                  <th scope="col">{t('users.environments')}</th>
                </tr>
              </thead>
              <tbody>
                {(p.spec.roles ?? []).map((r) => (
                  <tr key={r.name}>
                    <td>{r.name}</td>
                    <td><span className="chips">{(r.groups ?? []).map((g) => <span key={g} className="tag">{g}</span>)}</span></td>
                    <td><span className="chips">{(r.permissions ?? []).map((x) => <span key={x} className="tag">{t(`users.perm.${x}`)}</span>)}</span></td>
                    <td className="muted">{(r.environments ?? []).join(', ') || t('users.allEnvironments')}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </section>
      )}
      {editing && <ProjectDialog project={p} hubAdmin={me.data?.admin === true} onClose={() => setEditing(false)} />}
    </Page>
  )
}
