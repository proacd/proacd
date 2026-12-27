import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router-dom'
import { api, ApiError } from '../api'
import { ActivityChip } from '../components/ActivityChip'
import { ApplicationDialog } from '../components/ApplicationDialog'
import { Badge } from '../components/Badge'
import { CiWebhookDialog } from '../components/CiWebhookDialog'
import { EnvironmentSwitch } from '../components/EnvironmentSwitch'
import { HistoryPanel } from '../components/HistoryPanel'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { PauseButton, PausedChip } from '../components/PauseButton'
import { ResourceTree } from '../components/ResourceTree'
import { Empty, ErrorBox, Loading } from '../components/State'
import { SyncButton } from '../components/SyncButton'
import { UnitEnvironments } from '../components/UnitEnvironments'
import { ago, formatTime, shortRevision } from '../format'
import type { ResourceRef } from '../types'
import { appKey, buildUnits, environmentLabel } from '../units'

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
  const [webhook, setWebhook] = useState(false)
  const config = useQuery({ queryKey: ['config-repository'], queryFn: api.configRepository })
  const applications = useQuery({ queryKey: ['applications'], queryFn: api.applications })
  const pipelines = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const [section, setSection] = useState<'envs' | 'config' | 'history'>('envs')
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
  // Managed by ProaCD: the templates are of the application, the values and the version are in ProaCD's repository.
  const managed = Boolean(config.data?.connected) && a.spec.source.values?.repository === config.data?.name
  // The same application in its other environments.
  const others = (applications.data ?? []).filter((x) => appKey(x) !== appKey(a))
  const unit = buildUnits([a, ...others], pipelines.data ?? [], config.data?.connected ? config.data.name : undefined)
    .find((u) => u.apps.some((x) => appKey(x) === appKey(a)))!
  const pipeline = (pipelines.data ?? []).find((p) => p.spec.project === a.spec.project && a.spec.source.values &&
    p.spec.stages.some((x) => x.path?.startsWith(`${a.spec.source.values!.path}/`)))
  // With several environments, the page says loudly which one all of it is about.
  const environment = unit.apps.length > 1 ? environmentLabel(a) : undefined
  const project = (projects.data ?? []).find((p) => p.metadata.name === a.spec.project)
  const sections = (['envs', 'config', 'history'] as const).filter((x) => x !== 'config' || canEdit)

  return (
    <Page
      eyebrow={project ? (
        <Link className="eyebrow__link" to={`/projects/${project.metadata.namespace}/${project.metadata.name}`} title={t('apps.openProject', { name: a.spec.project })}>
          <Icon name="folder" size={13} />{a.spec.project}<Icon name="arrow" size={12} />
        </Link>
      ) : a.spec.project}
      title={unit.apps.length > 1 ? unit.name : a.metadata.name}
      back={back}
      badge={environment && <EnvironmentSwitch apps={unit.apps} current={a} />}
      actions={(
        <>
          <Badge status={s.syncStatus ?? 'Unknown'} /><Badge status={s.healthStatus ?? 'Unknown'} /><PausedChip app={a} /><ActivityChip app={a} />
          {pipeline && (
            <Link className="btn" to={`/pipelines#${pipeline.metadata.namespace}/${pipeline.metadata.name}`}>
              <Icon name="pipelines" size={15} />{t('apps.viewPipeline')}
            </Link>
          )}
          {canSync && <PauseButton app={a} />}
          <SyncButton app={a} environment={environment} />
        </>
      )}
    >
      <div className="tabs sections" role="group" aria-label={t('unit.sections')}>
        {sections.map((x) => (
          <button key={x} className="tab" aria-pressed={section === x} onClick={() => setSection(x)}>{t(`unit.${x}`)}</button>
        ))}
      </div>

      {section === 'envs' && (<>
      <UnitEnvironments unit={unit} current={a} canEdit={canEdit} managed={managed} />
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
          <span><span className="pennant">{shortRevision(a.spec.source.values ? s.templatesRevision : s.revision)}</span></span>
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
      </>)}
      {section === 'config' && (
        <div className="choices">
          {managed && (
            <Link className="choice" to={`/applications/${namespace}/${name}/values`}>
              <Icon name="edit" size={20} /><strong>{t('managed.values')}</strong><span className="muted">{t('unit.valuesText')}</span>
            </Link>
          )}
          {pipeline && (
            <button type="button" className="choice" onClick={() => setWebhook(true)}>
              <Icon name="pipelines" size={20} /><strong>{t('ci.title')}</strong><span className="muted">{t('ci.choice')}</span>
            </button>
          )}
          <button type="button" className="choice" onClick={() => setEditing(true)}>
            <Icon name="edit" size={20} /><strong>{t('unit.settings')}</strong><span className="muted">{t('unit.settingsText')}</span>
          </button>
        </div>
      )}
      {section === 'history' && <HistoryPanel key={appKey(a)} app={a} canRollback={canSync} />}
      {webhook && pipeline && <CiWebhookDialog pipeline={pipeline} onClose={() => setWebhook(false)} />}
      {editing && <ApplicationDialog application={a} onClose={() => setEditing(false)} />}
    </Page>
  )
}
