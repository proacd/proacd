import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { Page } from '../components/Page'
import { Empty, ErrorBox, Loading } from '../components/State'
import { ago } from '../format'

export function Clusters() {
  const { t, i18n } = useTranslation()
  const q = useQuery({ queryKey: ['clusters'], queryFn: api.clusters, refetchInterval: 10_000 })
  const apps = useQuery({ queryKey: ['applications'], queryFn: api.applications, refetchInterval: 10_000 })
  const perCluster = new Map<string, number>()
  for (const a of apps.data ?? []) {
    perCluster.set(a.spec.destination.cluster, (perCluster.get(a.spec.destination.cluster) ?? 0) + 1)
  }

  return (
    <Page eyebrow={t('nav.fleet')} title={t('clusters.title')}>
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data?.length === 0 && (
        <div className="panel"><Empty title={t('clusters.noneYet')}>{t('clusters.noneYetHint')}</Empty></div>
      )}
      <div className="cards">
        {q.data?.map((c) => {
          const on = !!c.status?.connected
          return (
            <article key={`${c.metadata.namespace}/${c.metadata.name}`} className="panel cluster">
              <div className="cluster__top">
                <div>
                  <h2 className="cluster__name">{c.spec.displayName ?? c.metadata.name}</h2>
                  <div className="cluster__id">{c.metadata.name}</div>
                </div>
                <span className={`beacon ${on ? 'beacon--on' : 'beacon--off'}`}>
                  <span className="beacon__dot" aria-hidden="true" />
                  {t(on ? 'clusters.connected' : 'clusters.disconnected')}
                </span>
              </div>
              <dl className="facts">
                <div className="fact"><dt>{t('clusters.kubernetes')}</dt><dd>{c.status?.kubernetesVersion ?? '–'}</dd></div>
                <div className="fact"><dt>{t('clusters.agent')}</dt><dd>{c.status?.agentVersion ?? '–'}</dd></div>
                <div className="fact"><dt>{t('clusters.lastSeen')}</dt><dd>{ago(c.status?.lastHeartbeat, i18n.language)}</dd></div>
                <div className="fact"><dt>{t('nav.applications')}</dt><dd>{perCluster.get(c.metadata.name) ?? 0}</dd></div>
              </dl>
            </article>
          )
        })}
      </div>
    </Page>
  )
}
