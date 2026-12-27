import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Fragment, useEffect, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { ApproveDialog, type Pending } from '../components/ApproveDialog'
import { Badge } from '../components/Badge'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { ProjectGroups, useProjectOrder } from '../components/ProjectGroups'
import { ProjectIcon } from '../components/ProjectIcon'
import { Empty, ErrorBox, Loading } from '../components/State'
import { useToast } from '../components/Toast'
import { shortRevision, stageMessage, until } from '../format'
import { administers } from './Environments'
import { runningVersion } from '../units'
import type { Pipeline, Stage, StageStatus } from '../types'

type Urgency = 'gate' | 'failed' | 'moving' | 'scheduled' | 'done' | 'ahead'

function urgency(phase?: string): Urgency {
  switch (phase) {
    case 'WaitingApproval': return 'gate'
    case 'Failed': return 'failed'
    case 'Approved':
    case 'Promoting': return 'moving'
    case 'Scheduled': return 'scheduled'
    case 'Healthy': return 'done'
    default: return 'ahead'
  }
}

const order: Urgency[] = ['gate', 'failed', 'moving', 'scheduled', 'ahead', 'done']
type Filter = 'all' | 'gate' | 'moving' | 'failed'

function statusOf(p: Pipeline, stage: string): StageStatus {
  return p.status?.stages?.find((x) => x.name === stage) ?? { name: stage }
}

/** The stage that most needs a person decides how the whole pipeline is shown. */
function worst(p: Pipeline): Urgency {
  const states = p.spec.stages.map((s) => urgency(statusOf(p, s.name).phase))
  return order.find((u) => states.includes(u)) ?? 'ahead'
}

const stateIcon: Record<Urgency, 'check' | 'lock' | 'alert' | 'sync' | 'clock' | null> = { done: 'check', gate: 'lock', failed: 'alert', moving: 'sync', scheduled: 'clock', ahead: null }

const summaryTone: Record<Urgency, string> = { gate: 'warn', failed: 'bad', moving: 'move', scheduled: 'muted', ahead: 'muted', done: 'good' }

const link = /(https?:\/\/\S+)/

/** A project, by where it lives and what it is called. */
export interface ProjectRef { namespace: string; name: string }

export function Pipelines({ project }: { project?: ProjectRef } = {}) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const [pending, setPending] = useState<Pending | null>(null)
  const [filter, setFilter] = useState<Filter>('all')
  const [order, setOrder] = useProjectOrder()
  const { pathname, hash } = useLocation()
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const mayCreate = project ? administers(me.data, project.name) : Boolean(me.data?.admin || me.data?.projects.some((x) => x.permissions.includes('admin')))
  const q = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines })
  const applications = useQuery({ queryKey: ['applications'], queryFn: api.applications })
  // Coming from an application, its pipeline is brought into view.
  const wanted = q.data ? decodeURIComponent(hash.slice(1)) : ''
  useEffect(() => {
    if (wanted) document.getElementById(wanted)?.scrollIntoView?.({ block: 'center' })
  }, [wanted])
  // A pipeline with everything in order is shown in short, until somebody asks for more.
  const [opened, setOpened] = useState<string[]>([])
  const versionIn = (p: Pipeline, environment?: string) => {
    const app = (applications.data ?? []).find((a) => a.spec.project === p.spec.project && a.spec.environment === environment &&
      a.spec.source.values && p.spec.stages.some((s) => s.path?.startsWith(`${a.spec.source.values!.path}/`)))
    return app ? runningVersion(app) : '–'
  }
  const approve = useMutation({
    mutationFn: (p: Pending) =>
      api.approve(p.pipeline.metadata.namespace, p.pipeline.metadata.name, p.stage, p.status.proposal ?? '', p.commit, p.tag),
    onSuccess: (_, p) => {
      toast(t('pipelines.approved', { pipeline: p.pipeline.metadata.name, stage: p.stage }))
      setPending(null)
      void qc.invalidateQueries({ queryKey: ['pipelines'] })
    },
  })

  // The server decides; this only decides whether to offer the buttons.
  const mayPromote = (project: string) => Boolean(me.data?.admin || me.data?.projects.some((x) => x.name === project && (x.permissions.includes('promote') || x.permissions.includes('admin'))))
  const promoteNow = useMutation({
    mutationFn: (v: { p: Pipeline; stage: string; proposal: string }) => api.promoteNow(v.p.metadata.namespace, v.p.metadata.name, v.stage, v.proposal),
    onSuccess: (_, v) => {
      toast(t('pipelines.promotingNow', { pipeline: v.p.metadata.name, stage: v.stage }))
      void qc.invalidateQueries({ queryKey: ['pipelines'] })
    },
    onError: (e) => toast(e instanceof Error ? e.message : String(e), 'bad'),
  })
  const pause = useMutation({
    mutationFn: (v: { p: Pipeline; paused: boolean }) => api.pausePipeline(v.p.metadata.namespace, v.p.metadata.name, v.paused),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['pipelines'] }),
    onError: (e) => toast(e instanceof Error ? e.message : String(e), 'bad'),
  })

  const all = (q.data ?? []).filter((p) => !project || p.spec.project === project.name)
  const has = (p: Pipeline, u: Urgency) => p.spec.stages.some((s) => urgency(statusOf(p, s.name).phase) === u)
  const tabs: { id: Filter; label: string; n: number }[] = [
    { id: 'all', label: t('apps.filterAll'), n: all.length },
    { id: 'gate', label: t('pipelines.tabGate'), n: all.filter((p) => has(p, 'gate')).length },
    { id: 'moving', label: t('status.Promoting'), n: all.filter((p) => has(p, 'moving')).length },
    { id: 'failed', label: t('status.Failed'), n: all.filter((p) => has(p, 'failed')).length },
  ]
  const shown = all
    .filter((p) => filter === 'all' || has(p, filter))
    .sort((x, y) => order.indexOf(worst(x)) - order.indexOf(worst(y)) || x.metadata.name.localeCompare(y.metadata.name))

  const card = (p: Pipeline) => {
    const w = worst(p)
    const key = `${p.metadata.namespace}/${p.metadata.name}`
    const healthy = p.spec.stages.every((s) => urgency(statusOf(p, s.name).phase) === 'done')
    // In order means healthy and running the same version everywhere: an unknown version does not count as the same.
    const versions = new Set(p.spec.stages.map((s) => versionIn(p, s.environment)))
    const behind = versions.size > 1 && !versions.has('–')
    const calm = healthy && versions.size === 1 && !versions.has('–') && !p.status?.images?.some((x) => x.message)
    const short = calm && !opened.includes(key)
    // The boat is at the last port, counting from the first, that runs the version that entered the route.
    const newest = versionIn(p, p.spec.stages[0]?.environment)
    const stopped = p.spec.stages.findIndex((s) => versionIn(p, s.environment) !== newest)
    const boat = newest === '–' ? -1 : (stopped < 0 ? p.spec.stages.length : stopped) - 1
    return (
      <article key={`${p.metadata.namespace}/${p.metadata.name}`} id={key} className={`panel pipe pipe--${w}${short ? ' pipe--short' : ''}`}>
        <header className="pipe__head">
          <ProjectIcon name={p.spec.project} size={34} />
          <div className="pipe__id">
            <h2 className="pipe__name">{p.metadata.name}</h2>
            <span className="muted">{p.spec.project}</span>
          </div>
          {!short && <span className="steps" role="img" aria-label={t('pipelines.progress', { done: p.spec.stages.filter((s) => urgency(statusOf(p, s.name).phase) === 'done').length, total: p.spec.stages.length })}>
            {p.spec.stages.map((s) => <i key={s.name} className={`steps__bar steps__bar--${urgency(statusOf(p, s.name).phase)}`} />)}
          </span>}
          {short && <span className="pipe__version" title={t('pipelines.sameVersion')}><strong className="mono">{[...versions][0]}</strong><span className="muted">{t('pipelines.sameVersion')}</span></span>}
          {calm && (
            <button type="button" className="btn btn--small pipe__more" aria-expanded={!short}
              onClick={() => setOpened((old) => (old.includes(key) ? old.filter((x) => x !== key) : [...old, key]))}>
              <Icon name="chevron" size={14} />{t(short ? 'pipelines.details' : 'pipelines.lessDetails')}
            </button>
          )}
          <span className={`chip chip--${healthy && behind ? 'warn' : summaryTone[w]}`}>
            <span className="chip__dot" aria-hidden="true" />
            {t(healthy && behind ? 'pipelines.versionsDiffer' : `pipelines.summary.${w}`)}
          </span>
          {p.spec.paused && <span className="chip chip--warn"><Icon name="pause" size={12} />{t('pipelines.paused')}</span>}
          {mayPromote(p.spec.project) && (
            <button
              className="icon-tab" data-tip={t(p.spec.paused ? 'pipelines.resumeTitle' : 'pipelines.pauseTitle')}
              aria-label={`${t(p.spec.paused ? 'pipelines.resume' : 'pipelines.pause')}: ${p.metadata.name}`}
              disabled={pause.isPending} aria-busy={pause.isPending && pause.variables?.p === p} onClick={() => pause.mutate({ p, paused: !p.spec.paused })}
            >
              <Icon name={p.spec.paused ? 'play' : 'pause'} size={15} />
            </button>
          )}
          {administers(me.data, p.spec.project) && (
            <Link className="icon-tab" data-tip={t('common.edit')} aria-label={`${t('common.edit')}: ${p.metadata.name}`}
              to={`/pipelines/${p.metadata.namespace}/${p.metadata.name}/edit`} state={{ from: pathname }}>
              <Icon name="edit" size={15} />
            </Link>
          )}
        </header>
        {!short && (<>
        {(p.spec.images ?? []).length > 0 && (
          <ul className="pipe__images">
            {p.spec.images?.map((img) => {
              const s = p.status?.images?.find((x) => x.name === img.name)
              return (
                <li key={img.name}>
                  <Icon name="layers" size={13} />
                  <strong>{img.name}</strong>
                  <span className="mono">{img.repository}{s?.written ? `:${s.written}` : ''}</span>
                  {s?.latest && s.latest !== s.written && <span className="chip chip--warn">{t('pipelines.images.newer', { tag: s.latest })}</span>}
                  {s?.message && <span className="muted">{s.message}</span>}
                </li>
              )
            })}
          </ul>
        )}
        <ol className="flow">
          {p.spec.stages.map((stage, i) => (
            <Fragment key={stage.name}>
              {i > 0 && (
                <li className={`flow__link${stage.approval?.required ? ' flow__link--gate' : ''}`} aria-hidden="true">
                  <Icon name={stage.approval?.required ? 'lock' : stage.promoteAfter ? 'clock' : 'arrow'} size={14} />
                </li>
              )}
              <StageCard
                version={versionIn(p, stage.environment)}
                boat={i === boat ? newest : undefined}
                stage={stage}
                status={statusOf(p, stage.name)}
                canPromote={mayPromote(p.spec.project) && !p.spec.paused}
                promoting={promoteNow.isPending && promoteNow.variables?.p === p && promoteNow.variables.stage === stage.name}
                onPromoteNow={(proposal) => promoteNow.mutate({ p, stage: stage.name, proposal })}
                onApprove={(status) => setPending({ pipeline: p, stage: stage.name, status })}
              />
            </Fragment>
          ))}
        </ol>
        </>)}
      </article>
    )
  }

  // Without a project open, the pipelines are under the one each belongs to.
  const groups = [...new Set(shown.map((p) => p.spec.project))].map((name) => {
    const rows = shown.filter((p) => p.spec.project === name)
    return {
      project: name,
      count: rows.length,
      bad: rows.filter((p) => has(p, 'failed')).length,
      warn: rows.filter((p) => has(p, 'gate')).length,
      children: <div className="stack">{rows.map(card)}</div>,
    }
  })

  return (
    <Page
      bare={Boolean(project)} eyebrow={t('nav.fleet')} title={t('pipelines.title')}
      actions={mayCreate && (
        <Link className="btn btn--primary" to={project ? `/pipelines/new?project=${encodeURIComponent(project.name)}` : '/pipelines/new'} state={{ from: pathname }}>
          <Icon name="plus" size={16} />{t('pipelines.new')}
        </Link>
      )}
    >
      {all.length > 0 && (
        <div className="filters">
          <div className="tabs" role="group" aria-label={t('pipelines.filter')}>
            {tabs.map((x) => (
              <button key={x.id} className="tab" aria-pressed={filter === x.id} onClick={() => setFilter(x.id)}>
                {x.label}<span className="tab__n">{x.n}</span>
              </button>
            ))}
          </div>
        </div>
      )}
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data && all.length === 0 && (
        <div className="panel"><Empty title={t('pipelines.noneYet')}>{t('pipelines.noneYetHint')}</Empty></div>
      )}
      {q.data && all.length > 0 && shown.length === 0 && (
        <div className="panel"><Empty title={t('pipelines.noMatch')} /></div>
      )}

      {project ? <div className="stack">{shown.map(card)}</div> : (
        <ProjectGroups groups={groups} order={order} setOrder={setOrder} collapsedKey="proacd.pipelines.collapsed" />
      )}

      {pending && (
        <ApproveDialog
          pending={pending}
          busy={approve.isPending}
          error={approve.error}
          onCancel={() => { approve.reset(); setPending(null) }}
          onConfirm={(commit, tag) => approve.mutate({ ...pending, commit, tag })}
        />
      )}
    </Page>
  )
}

function Message({ text }: { text: string }) {
  const { t } = useTranslation()
  // A merge request address becomes a link, in the place where the controller wrote it.
  return (
    <p className="flow__msg">
      {text.split(link).map((part, i) =>
        link.test(part) ? (
          <a key={i} href={part} target="_blank" rel="noreferrer noopener">{t('pipelines.mergeRequest')}</a>
        ) : (
          part
        ),
      )}
    </p>
  )
}

function StageCard({ stage, version, boat, status, canPromote, promoting, onPromoteNow, onApprove }: {
  stage: Stage
  version: string
  /** The newest version, when this is the port it reached. */
  boat?: string
  status: StageStatus
  canPromote: boolean
  promoting: boolean
  onPromoteNow: (proposal: string) => void
  onApprove: (s: StageStatus) => void
}) {
  const { t } = useTranslation()
  const state = urgency(status.phase)
  const scheduled = status.phase === 'Scheduled'
  // The countdown says what the long message of a scheduled stage says.
  const message = scheduled ? '' : stageMessage(status.message)
  return (
    <li className={`flow__stage flow__stage--${state}`}>
      <div className="flow__top">
        <span className={`flow__icon${boat ? ' flow__icon--boat' : ''}`} aria-hidden="true">
          {boat && state !== 'failed' && state !== 'gate' ? <Icon name="boat" size={20} />
            : <Icon name={stateIcon[state] && state !== 'done' ? stateIcon[state]! : 'anchor'} size={16} className={state === 'moving' ? 'spin' : undefined} />}
        </span>
        <div className="flow__who">
          <span className="flow__name">{stage.name}</span>
          <span className="flow__env" title={stage.environment}>{stage.environment}</span>
        </div>
      </div>
      <div className="flow__meta">
        <Badge status={status.phase ?? 'Idle'} />
        {version !== '–' ? <span className="pennant">{version}</span> : status.revision && <span className="pennant">{shortRevision(status.revision)}</span>}
      </div>
      {stage.approval?.required && state !== 'gate' && !scheduled && (
        <span className="flow__gate"><Icon name="lock" size={13} />{t('pipelines.approvalRequired')}</span>
      )}
      {scheduled && status.promoteAt && (
        <span className="flow__gate" title={new Date(status.promoteAt).toLocaleString()}>
          <Icon name="clock" size={13} />{t('pipelines.promoteIn', { time: until(status.promoteAt) })}
        </span>
      )}
      {scheduled && status.proposal && canPromote && (
        <button className="btn btn--small flow__approve" data-tip={t('pipelines.promoteNowTitle')} disabled={promoting} aria-busy={promoting} onClick={() => onPromoteNow(status.proposal!)}>
          <Icon name="arrow" size={14} />{t('pipelines.promoteNow')}
        </button>
      )}
      {boat && <span className="sr-only">{t('pipelines.flow.boatHere', { version: boat })}</span>}
      {message && <Message text={message} />}
      {status.phase === 'WaitingApproval' && status.proposal && (
        <button className="btn btn--warn flow__approve" onClick={() => onApprove(status)}>
          <Icon name="check" size={16} />{t('pipelines.approve')}
        </button>
      )}
    </li>
  )
}
