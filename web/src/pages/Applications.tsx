import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import type { ReactNode } from 'react'
import { api } from '../api'
import { Badge } from '../components/Badge'
import { Icon } from '../components/Icon'
import { ProjectIcon } from '../components/ProjectIcon'
import { Page } from '../components/Page'
import { Empty, ErrorBox, Loading } from '../components/State'
import { SyncButton } from '../components/SyncButton'
import { ago, countApps, shortRevision } from '../format'
import type { Application } from '../types'

type View = 'tiles' | 'list'

/** One word for the whole application: the thing that most needs attention wins. */
function overall(a: Application): { tone: 'good' | 'warn' | 'bad' | 'move' | 'muted'; status: string } {
  const health = a.status?.healthStatus
  const sync = a.status?.syncStatus
  if (health === 'Degraded' || health === 'Missing') return { tone: 'bad', status: health }
  if (!health || health === 'Unknown' || !sync || sync === 'Unknown') return { tone: 'muted', status: 'Unknown' }
  if (sync === 'OutOfSync') return { tone: 'warn', status: 'OutOfSync' }
  if (health === 'Progressing') return { tone: 'move', status: 'Progressing' }
  return { tone: 'good', status: 'Healthy' }
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return <div className="tile__row"><dt>{label}</dt><dd>{children}</dd></div>
}

type Filter = 'all' | 'outOfSync' | 'unhealthy' | 'progressing'

const matches: Record<Filter, (a: Application) => boolean> = {
  all: () => true,
  outOfSync: (a) => a.status?.syncStatus === 'OutOfSync',
  unhealthy: (a) => a.status?.healthStatus === 'Degraded' || a.status?.healthStatus === 'Missing',
  progressing: (a) => a.status?.healthStatus === 'Progressing',
}

export function Applications() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const [text, setText] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [view, setViewState] = useState<View>(() => (localStorage.getItem('proacd.apps.view') === 'list' ? 'list' : 'tiles'))
  const setView = (v: View) => { localStorage.setItem('proacd.apps.view', v); setViewState(v) }
  const q = useQuery({ queryKey: ['applications'], queryFn: api.applications, refetchInterval: 10_000 })

  const all = q.data ?? []
  const counts = countApps(all)
  const tabs: { id: Filter; label: string; n: number }[] = [
    { id: 'all', label: t('apps.filterAll'), n: counts.total },
    { id: 'outOfSync', label: t('status.OutOfSync'), n: counts.outOfSync },
    { id: 'unhealthy', label: t('overview.unhealthy'), n: counts.unhealthy },
    { id: 'progressing', label: t('status.Progressing'), n: counts.progressing },
  ]
  const [group, setGroupState] = useState(() => localStorage.getItem('proacd.apps.group') === '1')
  const setGroup = (g: boolean) => { localStorage.setItem('proacd.apps.group', g ? '1' : '0'); setGroupState(g) }
  const needle = text.trim().toLowerCase()
  const items = all.filter((a) =>
    matches[filter](a) &&
    `${a.metadata.namespace}/${a.metadata.name} ${a.spec.project} ${a.spec.destination.cluster}`.toLowerCase().includes(needle),
  )

  const body = (rows: Application[]) =>
    view === 'tiles' ? (
      <div className="tiles">
        {rows.map((a) => {
          const href = `/applications/${a.metadata.namespace}/${a.metadata.name}`
          const s = a.spec.source
          return (
            <article key={`${a.metadata.namespace}/${a.metadata.name}`} className={`panel tile tile--${overall(a).tone}`}>
              <header className="tile__head">
                <ProjectIcon name={a.spec.project} size={34} />
                <div className="tile__id">
                  <Link className="tile__name" to={href}>{a.metadata.name}</Link>
                  <div className="tile__project">{a.spec.project}</div>
                </div>
                <span className={`beacon beacon--${overall(a).tone}`}>
                  <span className="beacon__dot" aria-hidden="true" />
                  {t(`status.${overall(a).status}`)}
                </span>
              </header>
              <dl className="tile__rows">
                <Row label={t('apps.destination')}>{a.spec.destination.cluster} <span className="muted">/ {a.spec.destination.namespace ?? '–'}</span></Row>
                <Row label={t('common.revision')}><span className="pennant" title={`${s.repository} · ${s.path ?? '/'} @ ${s.targetRevision ?? 'HEAD'}`}>{shortRevision(a.status?.revision)}</span> <span className="muted">· {ago(a.status?.lastSyncedAt, i18n.language)}</span></Row>
              </dl>
              <footer className="tile__foot">
                <SyncButton app={a} tile />
                <Link className="btn btn--small" to={href}>{t('apps.details')}</Link>
              </footer>
            </article>
          )
        })}
      </div>
    ) : (
      <div className="panel list">
        <table>
          <thead>
            <tr>
              <th scope="col">{t('common.name')}</th>
              <th scope="col">{t('apps.destination')}</th>
              <th scope="col">{t('apps.syncStatus')}</th>
              <th scope="col">{t('apps.health')}</th>
              <th scope="col">{t('common.revision')}</th>
              <th scope="col">{t('apps.lastSynced')}</th>
              <th scope="col"><span className="sr-only">{t('common.actions')}</span></th>
            </tr>
          </thead>
          <tbody>
            {rows.map((a) => (
              <tr key={`${a.metadata.namespace}/${a.metadata.name}`} onClick={() => navigate(`/applications/${a.metadata.namespace}/${a.metadata.name}`)}>
                <td>
                  <Link className="list__name" to={`/applications/${a.metadata.namespace}/${a.metadata.name}`} onClick={(e) => e.stopPropagation()}>
                    {a.metadata.name}
                  </Link>
                  <div className="list__sub">{a.spec.project}</div>
                </td>
                <td>
                  <span className="dest">{a.spec.destination.cluster}<Icon name="arrow" size={13} />{a.spec.destination.namespace ?? '–'}</span>
                </td>
                <td><Badge status={a.status?.syncStatus ?? 'Unknown'} /></td>
                <td><Badge status={a.status?.healthStatus ?? 'Unknown'} /></td>
                <td><span className="pennant">{shortRevision(a.status?.revision)}</span></td>
                <td className="muted">{ago(a.status?.lastSyncedAt, i18n.language)}</td>
                <td style={{ textAlign: 'right' }}><SyncButton app={a} compact /></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    )

  const byProject = new Map<string, Application[]>()
  for (const a of items) byProject.set(a.spec.project, [...(byProject.get(a.spec.project) ?? []), a])
  const groups = [...byProject.entries()].sort(([x], [y]) => x.localeCompare(y))

  return (
    <Page eyebrow={t('nav.fleet')} title={t('apps.title')}>
      <div className="filters">
        <div className="tabs" role="group" aria-label={t('apps.filter')}>
          {tabs.map((x) => (
            <button key={x.id} className="tab" aria-pressed={filter === x.id} onClick={() => setFilter(x.id)}>
              {x.label}<span className="tab__n">{x.n}</span>
            </button>
          ))}
        </div>
        <div className="views" role="group" aria-label={t('apps.view')}>
          <button className="views__opt" aria-pressed={view === 'tiles'} aria-label={t('apps.viewTiles')} title={t('apps.viewTiles')} onClick={() => setView('tiles')}><Icon name="tiles" size={16} /></button>
          <button className="views__opt" aria-pressed={view === 'list'} aria-label={t('apps.viewList')} title={t('apps.viewList')} onClick={() => setView('list')}><Icon name="list" size={16} /></button>
        </div>
        <button className="tab" aria-pressed={group} onClick={() => setGroup(!group)}>
          <Icon name="folder" size={15} />{t('apps.groupByProject')}
        </button>
        <label className="search">
          <span className="sr-only">{t('apps.search')}</span>
          <Icon name="search" size={16} />
          <input type="search" value={text} placeholder={t('apps.search')} onChange={(e) => setText(e.target.value)} />
        </label>
      </div>

      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data && items.length === 0 && (
        <div className="panel"><Empty title={all.length === 0 ? t('apps.noneYet') : t('apps.noMatch')}>{all.length === 0 ? t('apps.noneYetHint') : undefined}</Empty></div>
      )}
      {items.length > 0 && !group && body(items)}
      {items.length > 0 && group && groups.map(([project, rows]) => (
        <section key={project} className="group" aria-label={project}>
          <h2 className="group__head">
            <ProjectIcon name={project} size={26} />
            <span className="group__name">{project}</span>
            <span className="group__n">{rows.length}</span>
            <span className="group__state">
              {rows.some((r) => r.status?.healthStatus === 'Degraded' || r.status?.healthStatus === 'Missing') && <i className="tone-bad" />}
              {rows.some((r) => r.status?.syncStatus === 'OutOfSync') && <i className="tone-warn" />}
            </span>
          </h2>
          {body(rows)}
        </section>
      ))}
    </Page>
  )
}
