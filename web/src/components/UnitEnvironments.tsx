import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useLocation } from 'react-router-dom'
import { api } from '../api'
import type { Application, Stage } from '../types'
import { appKey, environmentLabel, type Unit, imageVersion } from '../units'
import { AddEnvironmentDialog } from './AddEnvironmentDialog'
import { ActivityChip } from './ActivityChip'
import { ApproveDialog, type Pending } from './ApproveDialog'
import { Badge } from './Badge'
import { Icon } from './Icon'
import { useToast } from './Toast'

/** The environments of an application side by side, and how a change goes from one to the next. */
export function UnitEnvironments({ unit, current, canEdit, managed }: { unit: Unit; current: Application; canEdit: boolean; managed: boolean }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const [pending, setPending] = useState<Pending | null>(null)
  const { pathname } = useLocation()
  const pipeline = unit.pipeline
  const [adding, setAdding] = useState(false)
  const environments = useQuery({ queryKey: ['environments'], queryFn: api.environments, enabled: canEdit && managed })
  // Those of the project the application is not in yet.
  const available = (environments.data ?? []).filter((e) => e.spec.project === unit.project && !unit.apps.some((a) => a.spec.environment === e.metadata.name))
    .map((e) => e.metadata.name)
  const approve = useMutation({
    mutationFn: (p: Pending) => api.approve(p.pipeline.metadata.namespace, p.pipeline.metadata.name, p.stage, p.status.proposal ?? '', p.commit, p.tag),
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
      {canEdit && managed && available.length > 0 && (
        <div>
          <button type="button" className="btn btn--small" onClick={() => setAdding(true)}><Icon name="plus" size={14} />{t('unit.addEnvironment')}</button>
        </div>
      )}
      {adding && <AddEnvironmentDialog unit={unit} current={current} available={available} onClose={() => setAdding(false)} />}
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
            ? <Link className="btn btn--small" to={`/pipelines/${pipeline.metadata.namespace}/${pipeline.metadata.name}/edit`} state={{ from: pathname }}><Icon name="edit" size={14} />{t('unit.editRules')}</Link>
            : <Link className="btn btn--small" to="/projects">{t('unit.openProject')}</Link>)}
        </section>
      )}
      {pending && (
        <ApproveDialog pending={pending} busy={approve.isPending} error={approve.error} onCancel={() => setPending(null)} onConfirm={(commit, tag) => approve.mutate({ ...pending, commit, tag })} />
      )}
    </>
  )
}
