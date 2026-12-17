import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { api } from '../api'
import { Badge } from '../components/Badge'
import { Gauge } from '../components/Gauge'
import { Icon, type IconName } from '../components/Icon'
import { Page } from '../components/Page'
import { Empty, ErrorBox, Loading } from '../components/State'
import { ago, countApps, stageMessage } from '../format'

interface Attention {
  key: string
  to: string
  tone: 'ask' | 'warn' | 'bad'
  icon: IconName
  title: string
  why: string
}

export function Overview() {
  const { t, i18n } = useTranslation()
  const apps = useQuery({ queryKey: ['applications'], queryFn: api.applications, refetchInterval: 10_000 })
  const pipelines = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines, refetchInterval: 10_000 })
  const clusters = useQuery({ queryKey: ['clusters'], queryFn: api.clusters, refetchInterval: 10_000 })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  // The projects live in the namespace of the hub; what a pipeline belongs to is told by its spec.
  const projectPath = (project: string) => `/projects/${me.data?.hubNamespace ?? 'proacd-system'}/${project}/pipelines`

  const loading = apps.isLoading || pipelines.isLoading || clusters.isLoading
  const failed = apps.error ?? pipelines.error ?? clusters.error
  const a = apps.data ?? []
  const counts = countApps(a)
  const stages = (pipelines.data ?? []).flatMap((p) => (p.status?.stages ?? []).map((s) => ({ p, s })))
  const moving = stages.filter(({ s }) => s.phase === 'Promoting').length
  const waiting = stages.filter(({ s }) => s.phase === 'WaitingApproval').length
  const failedStages = stages.filter(({ s }) => s.phase === 'Failed').length
  const cl = clusters.data ?? []
  const online = cl.filter((c) => c.status?.connected).length

  const attention: Attention[] = [
    ...stages.filter(({ s }) => s.phase === 'WaitingApproval').map(({ p, s }) => ({
      key: `ap-${p.metadata.name}-${s.name}`, to: projectPath(p.spec.project), tone: 'ask' as const, icon: 'lock' as const,
      title: `${p.metadata.name} → ${s.name}`, why: t('overview.why.approval', { what: stageMessage(s.message) }),
    })),
    ...stages.filter(({ s }) => s.phase === 'Failed').map(({ p, s }) => ({
      key: `fl-${p.metadata.name}-${s.name}`, to: projectPath(p.spec.project), tone: 'bad' as const, icon: 'alert' as const,
      title: `${p.metadata.name} → ${s.name}`, why: stageMessage(s.message) || t('status.Failed'),
    })),
    ...a.filter((x) => x.status?.healthStatus === 'Degraded' || x.status?.healthStatus === 'Missing').map((x) => ({
      key: `hl-${x.metadata.name}`, to: `/applications/${x.metadata.namespace}/${x.metadata.name}`, tone: 'bad' as const,
      icon: 'alert' as const, title: x.metadata.name, why: t(`status.${x.status?.healthStatus}`),
    })),
    ...a.filter((x) => x.status?.syncStatus === 'OutOfSync').map((x) => ({
      key: `os-${x.metadata.name}`, to: `/applications/${x.metadata.namespace}/${x.metadata.name}`, tone: 'warn' as const,
      icon: 'git' as const, title: x.metadata.name, why: t('overview.why.outOfSync'),
    })),
    ...cl.filter((c) => !c.status?.connected).map((c) => ({
      key: `cl-${c.metadata.name}`, to: '/clusters', tone: 'bad' as const, icon: 'clusters' as const,
      title: c.spec.displayName ?? c.metadata.name, why: t('overview.why.disconnected', { when: ago(c.status?.lastHeartbeat, i18n.language) }),
    })),
  ]

  const recent = [...a]
    .filter((x) => x.status?.lastSyncedAt)
    .sort((x, y) => (y.status?.lastSyncedAt ?? '').localeCompare(x.status?.lastSyncedAt ?? ''))
    .slice(0, 6)

  return (
    <Page eyebrow={t('nav.fleet')} title={t('overview.title')}>
      {loading && <Loading />}
      {failed && <ErrorBox error={failed} />}
      {!loading && !failed && (
        <>
          <div className="gauges">
            <Gauge
              label={t('overview.applications')} value={counts.total}
              slices={[
                { label: t('status.Synced'), value: counts.synced, tone: 'good' },
                { label: t('status.OutOfSync'), value: counts.outOfSync, tone: 'warn' },
                { label: t('status.Unknown'), value: counts.unknown, tone: 'muted' },
              ]}
            />
            <Gauge
              label={t('apps.health')} value={counts.healthy} of={counts.total}
              slices={[
                { label: t('status.Healthy'), value: counts.healthy, tone: 'good' },
                { label: t('status.Progressing'), value: counts.progressing, tone: 'move' },
                { label: t('overview.unhealthy'), value: counts.unhealthy, tone: 'bad' },
              ]}
            />
            <Gauge
              label={t('nav.pipelines')} value={waiting + moving + failedStages}
              slices={[
                { label: t('status.WaitingApproval'), value: waiting, tone: 'warn' },
                { label: t('status.Promoting'), value: moving, tone: 'move' },
                { label: t('status.Failed'), value: failedStages, tone: 'bad' },
              ]}
            />
            <Gauge
              label={t('nav.clusters')} value={online} of={cl.length}
              slices={[
                { label: t('clusters.connected'), value: online, tone: 'good' },
                { label: t('clusters.disconnected'), value: cl.length - online, tone: 'bad' },
              ]}
            />
          </div>

          <div className="split">
            <section className="panel" aria-labelledby="needs-title">
              <div className="panel__head"><h2 className="panel__title" id="needs-title">{t('overview.needsYou')}</h2></div>
              {attention.length === 0 ? (
                <Empty title={t('overview.allClear')}>{t('overview.allClearText')}</Empty>
              ) : (
                <ul className="todo">
                  {attention.map((x) => (
                    <li key={x.key}>
                      <Link to={x.to} className="todo__item">
                        <span className={`todo__icon todo__icon--${x.tone}`}><Icon name={x.icon} size={17} /></span>
                        <span style={{ minWidth: 0 }}>
                          <div className="todo__title">{x.title}</div>
                          <div className="todo__why">{x.why}</div>
                        </span>
                        <Icon name="arrow" size={16} className="todo__go" />
                      </Link>
                    </li>
                  ))}
                </ul>
              )}
            </section>

            <section className="panel" aria-labelledby="recent-title">
              <div className="panel__head"><h2 className="panel__title" id="recent-title">{t('overview.recent')}</h2></div>
              <ul className="recent">
                {recent.map((x) => (
                  <li key={x.metadata.name}>
                    <Link to={`/applications/${x.metadata.namespace}/${x.metadata.name}`} className="recent__item">
                      <span>
                        <span className="recent__name">{x.metadata.name}</span>
                        <span className="recent__when"> · {ago(x.status?.lastSyncedAt, i18n.language)}</span>
                      </span>
                      <Badge status={x.status?.healthStatus ?? 'Unknown'} />
                    </Link>
                  </li>
                ))}
              </ul>
            </section>
          </div>
        </>
      )}
    </Page>
  )
}
