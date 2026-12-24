import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useParams } from 'react-router-dom'
import { api, ApiError } from '../api'
import { ApplicationDialog } from '../components/ApplicationDialog'
import { Badge } from '../components/Badge'
import { HistoryPanel } from '../components/HistoryPanel'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { PauseButton, PausedChip } from '../components/PauseButton'
import { ResourceTree } from '../components/ResourceTree'
import { ValuesDialog } from '../components/ValuesDialog'
import { Empty, ErrorBox, Loading } from '../components/State'
import { SyncButton } from '../components/SyncButton'
import { ago, formatTime, shortRevision } from '../format'
import type { ResourceRef } from '../types'

function groupByKind(resources: ResourceRef[]): [string, ResourceRef[]][] {
  const groups = new Map<string, ResourceRef[]>()
  for (const r of resources) groups.set(r.kind, [...(groups.get(r.kind) ?? []), r])
  return [...groups.entries()].sort(([a], [b]) => a.localeCompare(b))
}

/** The managed objects by kind, with no live state: shown when the cluster cannot be read. */
function KindList({ groups }: { groups: [string, ResourceRef[]][] }) {
  return (
    <div className="kinds">
      {groups.map(([kind, items]) => (
        <div key={kind} className="kind">
          <div className="kind__head"><span className="kind__name">{kind}</span><span className="kind__n">{items.length}</span></div>
          <ul>
            {items.map((r) => (
              <li key={`${r.group}/${r.namespace}/${r.name}`}>{r.name}{r.namespace ? <span> · {r.namespace}</span> : null}</li>
            ))}
          </ul>
        </div>
      ))}
    </div>
  )
}

export function ApplicationDetail() {
  const { t, i18n } = useTranslation()
  const { namespace = '', name = '' } = useParams()
  const q = useQuery({
    queryKey: ['application', namespace, name],
    queryFn: () => api.application(namespace, name),
    retry: (count, err) => !(err instanceof ApiError && err.status === 404) && count < 2,
  })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const [editing, setEditing] = useState(false)
  const [editingValues, setEditingValues] = useState(false)
  const config = useQuery({ queryKey: ['config-repository'], queryFn: api.configRepository })
  const back = { to: '/applications', label: t('apps.title') }

  if (q.isLoading) return <Page title={name} back={back}><Loading /></Page>
  if (q.error instanceof ApiError && q.error.status === 404) {
    return <Page title={name} back={back}><div className="panel"><Empty title={t('apps.notFound')} /></div></Page>
  }
  if (q.isError) return <Page title={name} back={back}><ErrorBox error={q.error} onRetry={() => void q.refetch()} /></Page>
  const a = q.data
  if (!a) return null
  const s = a.status ?? {}
  const problems = (s.conditions ?? []).filter((c) => c.status !== 'True')
  const groups = groupByKind(s.resources ?? [])
  const canSync = Boolean(me.data?.admin || me.data?.projects.some((p) => p.name === a.spec.project && p.permissions.includes('sync')))
  const canEdit = Boolean(me.data?.admin || me.data?.projects.some((p) => p.name === a.spec.project && p.permissions.includes('admin')))
  // Written by ProaCD: in its repository, with the values and the version of one environment.
  const managed = a.spec.source.repository === config.data?.name && Boolean(config.data?.connected) &&
    Boolean(a.spec.source.path?.startsWith(`projects/${a.spec.project}/apps/`)) && a.spec.source.helm?.valueFiles?.length === 2

  return (
    <Page
      eyebrow={a.spec.project}
      title={a.metadata.name}
      back={back}
      actions={(
        <>
          <Badge status={s.syncStatus ?? 'Unknown'} /><Badge status={s.healthStatus ?? 'Unknown'} /><PausedChip app={a} />
          {canEdit && managed && <button className="btn" onClick={() => setEditingValues(true)}><Icon name="edit" size={15} />{t('managed.values')}</button>}
          {canEdit && <button className="btn" onClick={() => setEditing(true)}><Icon name="edit" size={15} />{t('common.edit')}</button>}
          {canSync && <PauseButton app={a} />}
          <SyncButton app={a} />
        </>
      )}
    >
      {problems.map((c) => (
        <div key={c.type} className="alert alert--bad" role="alert">
          <p>{c.message ?? c.reason}</p>
        </div>
      ))}

      <section className="panel voyage" aria-label={t('apps.route')}>
        <div className="voyage__end">
          <span className="voyage__label">{t('apps.source')}</span>
          <span className="voyage__main">{a.spec.source.repository}</span>
          <span className="voyage__sub mono">{a.spec.source.path ?? '/'} @ {a.spec.source.targetRevision ?? 'HEAD'}</span>
          <span><span className="pennant">{shortRevision(s.revision)}</span></span>
        </div>
        <div className="voyage__link" aria-hidden="true"><Icon name="arrow" size={18} /></div>
        <div className="voyage__end">
          <span className="voyage__label">{t('apps.destination')}</span>
          <span className="voyage__main">{a.spec.destination.cluster}</span>
          <span className="voyage__sub mono">{a.spec.destination.namespace ?? '–'}</span>
          <span className="muted" title={formatTime(s.lastSyncedAt, i18n.language)}>{t('apps.lastSynced')}: {ago(s.lastSyncedAt, i18n.language)}</span>
        </div>
      </section>

      {s.outOfSyncReason && (
        <section className="panel" aria-labelledby="why-title">
          <div className="panel__head"><h2 className="panel__title" id="why-title">{t('apps.outOfSync')}</h2></div>
          <div className="panel__body"><pre className="diff">{s.outOfSyncReason}</pre></div>
        </section>
      )}

      {(s.resources ?? []).length > 0 && (
        <section className="panel" aria-labelledby="res-title">
          <div className="panel__head">
            <h2 className="panel__title" id="res-title">{t('apps.resources')}</h2>
            <span className="muted mono">{s.resources?.length}</span>
          </div>
          <div className="panel__body">
            <ResourceTree namespace={namespace} name={name} fallback={<KindList groups={groups} />} />
          </div>
        </section>
      )}
      <HistoryPanel app={a} canRollback={canSync} />
      {editingValues && <ValuesDialog app={a} onClose={() => setEditingValues(false)} />}
      {editing && <ApplicationDialog application={a} onClose={() => setEditing(false)} />}
    </Page>
  )
}
