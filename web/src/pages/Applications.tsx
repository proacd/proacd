import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { api } from '../api'
import { Badge } from '../components/Badge'
import { Empty, ErrorBox, Loading } from '../components/State'
import { shortRevision } from '../format'

export function Applications() {
  const { t } = useTranslation()
  const [filter, setFilter] = useState('')
  const q = useQuery({ queryKey: ['applications'], queryFn: api.applications, refetchInterval: 10_000 })

  const items = (q.data ?? []).filter((a) =>
    `${a.metadata.namespace}/${a.metadata.name} ${a.spec.project}`.toLowerCase().includes(filter.toLowerCase()),
  )

  return (
    <section>
      <div className="page-head">
        <h1>{t('apps.title')}</h1>
        <input
          type="search"
          value={filter}
          placeholder={t('common.search')}
          aria-label={t('common.search')}
          onChange={(e) => setFilter(e.target.value)}
        />
      </div>
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data && items.length === 0 && <Empty />}
      {items.length > 0 && (
        <table>
          <thead>
            <tr>
              <th>{t('common.name')}</th>
              <th>{t('common.project')}</th>
              <th>{t('common.cluster')}</th>
              <th>{t('apps.syncStatus')}</th>
              <th>{t('apps.health')}</th>
              <th>{t('common.revision')}</th>
            </tr>
          </thead>
          <tbody>
            {items.map((a) => (
              <tr key={`${a.metadata.namespace}/${a.metadata.name}`}>
                <td>
                  <Link to={`/applications/${a.metadata.namespace}/${a.metadata.name}`}>{a.metadata.name}</Link>
                  <div className="muted small">{a.metadata.namespace}</div>
                </td>
                <td>{a.spec.project}</td>
                <td>{a.spec.destination.cluster}</td>
                <td><Badge status={a.status?.syncStatus ?? 'Unknown'} /></td>
                <td><Badge status={a.status?.healthStatus ?? 'Unknown'} /></td>
                <td><code>{shortRevision(a.status?.revision)}</code></td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  )
}
