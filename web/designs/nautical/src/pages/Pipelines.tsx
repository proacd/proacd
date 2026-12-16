import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { Badge } from '../components/Badge'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { Empty, ErrorBox, Loading } from '../components/State'
import { useToast } from '../components/Toast'
import { shortRevision, stageMessage } from '../format'
import type { Pipeline, Stage, StageStatus } from '../types'

interface Pending {
  pipeline: Pipeline
  stage: string
  status: StageStatus
}

type PortState = 'done' | 'moving' | 'gate' | 'failed' | 'ahead'

function portState(phase?: string): PortState {
  switch (phase) {
    case 'Healthy': return 'done'
    case 'Promoting': return 'moving'
    case 'WaitingApproval': return 'gate'
    case 'Failed': return 'failed'
    default: return 'ahead'
  }
}

const buoyIcon: Record<PortState, 'check' | 'sync' | 'lock' | 'alert' | null> = {
  done: 'check', moving: 'sync', gate: 'lock', failed: 'alert', ahead: null,
}

export function Pipelines() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const [pending, setPending] = useState<Pending | null>(null)
  const q = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines, refetchInterval: 10_000 })
  const approve = useMutation({
    mutationFn: (p: Pending) =>
      api.approve(p.pipeline.metadata.namespace, p.pipeline.metadata.name, p.stage, p.status.proposal ?? ''),
    onSuccess: (_, p) => {
      toast(t('pipelines.approved', { pipeline: p.pipeline.metadata.name, stage: p.stage }))
      setPending(null)
      void qc.invalidateQueries({ queryKey: ['pipelines'] })
    },
  })

  return (
    <Page eyebrow={t('nav.fleet')} title={t('pipelines.title')}>
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data?.length === 0 && (
        <div className="panel"><Empty title={t('pipelines.noneYet')}>{t('pipelines.noneYetHint')}</Empty></div>
      )}

      <div className="stack">
        {(q.data ?? []).map((p) => (
          <article key={`${p.metadata.namespace}/${p.metadata.name}`} className="panel route">
            <div className="route__head">
              <h2 className="route__name">{p.metadata.name}</h2>
              <span className="route__meta">{p.spec.project}</span>
            </div>
            <ol className="course">
              {p.spec.stages.map((stage, i) => (
                <Port
                  key={stage.name}
                  stage={stage}
                  status={p.status?.stages?.find((x) => x.name === stage.name) ?? { name: stage.name }}
                  first={i === 0}
                  onApprove={(status) => setPending({ pipeline: p, stage: stage.name, status })}
                />
              ))}
            </ol>
          </article>
        ))}
      </div>

      {pending && (
        <ApproveDialog
          pending={pending}
          busy={approve.isPending}
          error={approve.error}
          onCancel={() => { approve.reset(); setPending(null) }}
          onConfirm={() => approve.mutate(pending)}
        />
      )}
    </Page>
  )
}

function Port({ stage, status, first, onApprove }: {
  stage: Stage
  status: StageStatus
  first: boolean
  onApprove: (s: StageStatus) => void
}) {
  const { t } = useTranslation()
  const state = portState(status.phase)
  const icon = buoyIcon[state]
  const message = stageMessage(status.message)
  return (
    <li className="port" data-state={state}>
      {!first && <span className="port__line" aria-hidden="true" />}
      <span className="buoy" aria-hidden="true">{icon && <Icon name={icon} size={13} />}</span>
      <div className="port__name">
        <span className="port__stage">{stage.name}</span>
        <span className="port__env" title={stage.environment}>{stage.environment}</span>
      </div>
      <div><Badge status={status.phase ?? 'Idle'} /></div>
      {status.revision && <div><span className="pennant">{shortRevision(status.revision)}</span></div>}
      {stage.approval?.required && state !== 'gate' && (
        <div className="port__gate"><Icon name="lock" size={13} />{t('pipelines.approvalRequired')}</div>
      )}
      {message && <p className="port__msg">{message}</p>}
      {status.phase === 'WaitingApproval' && status.proposal && (
        <div className="port__approve">
          <button className="btn btn--warn" onClick={() => onApprove(status)}>
            <Icon name="check" size={16} />{t('pipelines.approve')}
          </button>
        </div>
      )}
    </li>
  )
}

function ApproveDialog({ pending, busy, error, onCancel, onConfirm }: {
  pending: Pending
  busy: boolean
  error: unknown
  onCancel: () => void
  onConfirm: () => void
}) {
  const { t } = useTranslation()
  const cancel = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    cancel.current?.focus()
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && onCancel()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onCancel])

  return (
    <div className="overlay" onClick={onCancel}>
      <div className="dialog" role="dialog" aria-modal="true" aria-labelledby="approve-title" onClick={(e) => e.stopPropagation()}>
        <div className="dialog__route">
          {pending.pipeline.metadata.name}<Icon name="arrow" size={16} />{pending.stage}
        </div>
        <h2 className="dialog__title" id="approve-title">{t('pipelines.approveTitle')}</h2>
        <p className="muted">{t('pipelines.approveText')}</p>
        {pending.status.message && <p className="dialog__what">{stageMessage(pending.status.message)}</p>}
        <p className="dialog__id">{t('pipelines.proposal')}: <code>{pending.status.proposal}</code></p>
        {error != null && <ErrorBox error={error} />}
        <div className="dialog__actions">
          <button ref={cancel} className="btn" onClick={onCancel}>{t('common.cancel')}</button>
          <button className="btn btn--warn" disabled={busy} onClick={onConfirm}>
            <Icon name="check" size={16} />{t('pipelines.approve')}
          </button>
        </div>
      </div>
    </div>
  )
}
