import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { Empty, ErrorBox, Loading } from '../components/State'
import { formatTime } from '../format'

export function Clusters() {
  const { t, i18n } = useTranslation()
  const q = useQuery({ queryKey: ['clusters'], queryFn: api.clusters, refetchInterval: 10_000 })

  return (
    <section>
      <div className="page-head"><h1>{t('clusters.title')}</h1></div>
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data?.length === 0 && <Empty />}
      {(q.data?.length ?? 0) > 0 && (
        <table>
          <thead>
            <tr>
              <th>{t('common.name')}</th>
              <th />
              <th>{t('clusters.kubernetes')}</th>
              <th>{t('clusters.agent')}</th>
              <th>{t('clusters.lastSeen')}</th>
            </tr>
          </thead>
          <tbody>
            {q.data?.map((c) => (
              <tr key={`${c.metadata.namespace}/${c.metadata.name}`}>
                <td>{c.spec.displayName ?? c.metadata.name}<div className="muted small">{c.metadata.name}</div></td>
                <td>
                  <span className={`badge badge-${c.status?.connected ? 'good' : 'bad'}`}>
                    {t(c.status?.connected ? 'clusters.connected' : 'clusters.disconnected')}
                  </span>
                </td>
                <td>{c.status?.kubernetesVersion ?? '–'}</td>
                <td>{c.status?.agentVersion ?? '–'}</td>
                <td>{formatTime(c.status?.lastHeartbeat, i18n.language)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </section>
  )
}
