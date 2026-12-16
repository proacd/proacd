import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { Badge } from '../components/Badge'
import { Empty, ErrorBox, Loading } from '../components/State'
import { shortRevision, stageMessage } from '../format'
import type { Pipeline, StageStatus } from '../types'

interface Pending {
  pipeline: Pipeline
  stage: string
  status: StageStatus
}

export function Pipelines() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [pending, setPending] = useState<Pending | null>(null)
  const q = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines, refetchInterval: 10_000 })
  const approve = useMutation({
    mutationFn: (p: Pending) =>
      api.approve(p.pipeline.metadata.namespace, p.pipeline.metadata.name, p.stage, p.status.proposal ?? ''),
    onSuccess: () => {
      setPending(null)
      void qc.invalidateQueries({ queryKey: ['pipelines'] })
    },
  })

  return (
    <section>
      <div className="page-head"><h1>{t('pipelines.title')}</h1></div>
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data?.length === 0 && <Empty />}

      {(q.data ?? []).map((p) => (
        <article key={`${p.metadata.namespace}/${p.metadata.name}`} className="card">
          <h2>{p.metadata.name} <span className="muted small">{p.spec.project}</span></h2>
          <ol className="stages">
            {p.spec.stages.map((stage) => {
              const st: StageStatus = p.status?.stages?.find((x) => x.name === stage.name) ?? { name: stage.name }
              return (
                <li key={stage.name} className="stage">
                  <div className="stage-name">{stage.name}</div>
                  <div className="muted small">{t('pipelines.environment')}: {stage.environment}</div>
                  <Badge status={st.phase ?? 'Idle'} />
                  <div className="muted small"><code>{shortRevision(st.revision)}</code></div>
                  {stage.approval?.required && <div className="small">{t('pipelines.approvalRequired')}</div>}
                  {st.message && <p className="small">{stageMessage(st.message)}</p>}
                  {st.phase === 'WaitingApproval' && st.proposal && (
                    <button className="primary" onClick={() => setPending({ pipeline: p, stage: stage.name, status: st })}>
                      {t('pipelines.approve')}
                    </button>
                  )}
                </li>
              )
            })}
          </ol>
        </article>
      ))}

      {pending && (
        <div className="overlay">
          <div className="dialog" role="dialog" aria-modal="true" aria-labelledby="approve-title">
            <h2 id="approve-title">{t('pipelines.approveTitle')}</h2>
            <p>{t('pipelines.approveText')}</p>
            <p><strong>{pending.pipeline.metadata.name} → {pending.stage}</strong></p>
            <p className="small">{stageMessage(pending.status.message)}</p>
            <p className="small">{t('pipelines.proposal')}: <code>{pending.status.proposal}</code></p>
            {approve.isError && <ErrorBox error={approve.error} />}
            <div className="actions">
              <button onClick={() => { approve.reset(); setPending(null) }}>{t('common.cancel')}</button>
              <button className="primary" disabled={approve.isPending} onClick={() => approve.mutate(pending)}>
                {t('pipelines.approve')}
              </button>
            </div>
          </div>
        </div>
      )}
    </section>
  )
}
