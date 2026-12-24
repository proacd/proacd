import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { api } from '../api'
import type { Application, Stage } from '../types'
import { appKey, environmentLabel, type Unit, imageVersion } from '../units'
import { ActivityChip } from './ActivityChip'
import { ApproveDialog, type Pending } from './ApproveDialog'
import { Badge } from './Badge'
import { Icon } from './Icon'
import { PipelineDialog } from './PipelineDialog'
import { useToast } from './Toast'

/** The environments of an application side by side, and how a change goes from one to the next. */
export function UnitEnvironments({ unit, current, canEdit }: { unit: Unit; current: Application; canEdit: boolean }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const [pending, setPending] = useState<Pending | null>(null)
  const [editingRules, setEditingRules] = useState(false)
  const pipeline = unit.pipeline
  const approve = useMutation({
    mutationFn: (p: Pending) => api.approve(p.pipeline.metadata.namespace, p.pipeline.metadata.name, p.stage, p.status.proposal ?? ''),
    onSuccess: (_, p) => {
      toast(t('pipelines.approved', { pipeline: p.pipeline.metadata.name, stage: p.stage }))
      setPending(null)
      void qc.invalidateQueries({ queryKey: ['pipelines'] })
    },
  })
  const stageOf = (a: Application) => pipeline?.spec.stages.find((s) => s.environment === a.spec.environment)
  const rule = (s: Stage) => (s.approval?.required ? t('unit.ruleApproval') : s.promoteAfter ? t('unit.ruleWait') : t('unit.ruleAuto'))

  return (
    <>
      <ol className="envcards" aria-label={t('unit.environments')}>
        {unit.apps.map((a) => {
          const stage = stageOf(a)
          const status = pipeline?.status?.stages?.find((x) => x.name === stage?.name)
          return (
            <li key={appKey(a)} className={`panel envcard${appKey(a) === appKey(current) ? ' envcard--on' : ''}`}>
              <Link className="envcard__name" aria-current={appKey(a) === appKey(current)} to={`/applications/${a.metadata.namespace}/${a.metadata.name}`}>
                {environmentLabel(a)}
              </Link>
              {appKey(a) === appKey(current) && unit.apps.length > 1 && <span className="envcard__here"><Icon name="check" size={12} />{t('unit.viewing')}</span>}
              {(a.status?.images ?? []).length > 0 && (
                <ul className="envcard__images" aria-label={t('unit.images')}>
                  {a.status!.images!.slice(0, 3).map((image) => {
                    const { name, version } = imageVersion(image)
                    // The name only tells something when there is more than one.
                    return <li key={image} title={image}>{a.status!.images!.length > 1 && <span className="muted">{name}</span>}<strong className="mono">{version}</strong></li>
                  })}
                  {a.status!.images!.length > 3 && <li className="muted" title={a.status!.images!.slice(3).join('\n')}>+{a.status!.images!.length - 3}</li>}
                </ul>
              )}
              <span className="envcard__state">
                <Badge status={a.status?.syncStatus ?? 'Unknown'} /> <Badge status={a.status?.healthStatus ?? 'Unknown'} /> <ActivityChip app={a} />
              </span>
              <span className="muted envcard__dest">{a.spec.destination.cluster} / {a.spec.destination.namespace ?? '–'}</span>
              {(status?.phase === 'Approved' || status?.phase === 'Promoting') && (
                <span className="chip activity" role="status">{t('status.Approved')}</span>
              )}
              {pipeline && status?.phase === 'WaitingApproval' && status.proposal && (
                <button type="button" className="btn btn--warn btn--small" onClick={() => setPending({ pipeline, stage: status.name, status })}>
                  <Icon name="check" size={14} />{t('pipelines.approve')}
                </button>
              )}
            </li>
          )
        })}
      </ol>
      {unit.apps.length > 1 && (
        <section className="panel rules" aria-label={t('unit.rules')}>
          <div>
            <strong>{t('unit.rules')}</strong>
            <p className="muted">
              {pipeline
                ? pipeline.spec.stages.slice(1).map((s, i) => `${pipeline.spec.stages[i].name} → ${s.name}: ${rule(s)}`).join(' · ')
                : t('unit.noRules')}
            </p>
          </div>
          {canEdit && (pipeline
            ? <button type="button" className="btn btn--small" onClick={() => setEditingRules(true)}><Icon name="edit" size={14} />{t('unit.editRules')}</button>
            : <Link className="btn btn--small" to="/projects">{t('unit.openProject')}</Link>)}
        </section>
      )}
      {pending && (
        <ApproveDialog pending={pending} busy={approve.isPending} error={approve.error} onCancel={() => setPending(null)} onConfirm={() => approve.mutate(pending)} />
      )}
      {editingRules && pipeline && <PipelineDialog pipeline={pipeline} onClose={() => setEditingRules(false)} />}
    </>
  )
}
