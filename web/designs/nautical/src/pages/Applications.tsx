import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import { api } from '../api'
import { Badge } from '../components/Badge'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { Empty, ErrorBox, Loading } from '../components/State'
import { SyncButton } from '../components/SyncButton'
import { ago, countApps, shortRevision } from '../format'
import type { Application } from '../types'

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
  const q = useQuery({ queryKey: ['applications'], queryFn: api.applications, refetchInterval: 10_000 })

  const all = q.data ?? []
  const counts = countApps(all)
  const tabs: { id: Filter; label: string; n: number }[] = [
    { id: 'all', label: t('apps.filterAll'), n: counts.total },
    { id: 'outOfSync', label: t('status.OutOfSync'), n: counts.outOfSync },
    { id: 'unhealthy', label: t('overview.unhealthy'), n: counts.unhealthy },
    { id: 'progressing', label: t('status.Progressing'), n: counts.progressing },
  ]
  const needle = text.trim().toLowerCase()
  const items = all.filter((a) =>
    matches[filter](a) &&
    `${a.metadata.namespace}/${a.metadata.name} ${a.spec.project} ${a.spec.destination.cluster}`.toLowerCase().includes(needle),
  )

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
      {items.length > 0 && (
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
              {items.map((a) => (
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
      )}
    </Page>
  )
}
