import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { manageableProjects, projectKey, projectNamespace, withCurrent } from '../manageable'
import { durationSeconds } from '../format'
import { environmentRank } from '../units'
import type { Pipeline, Stage } from '../types'
import { ChipsInput } from './ChipsInput'
import { Dialog } from './Dialog'
import { Icon } from './Icon'
import { fromImage, ImagesField, type ImageForm } from './ImagesField'
import { SelectInput } from './SelectInput'
import { useToast } from './Toast'

interface Props {
  /** The pipeline being edited; without it the dialog creates one. */
  pipeline?: Pipeline
  /** The project to start with, as "namespace/name", when creating. */
  project?: string
  onClose: () => void
}

interface StageForm {
  name: string
  environment: string
  path: string
  required: boolean
  groups: string[]
  /** The wait before promoting into the stage: a number of hours or days; empty or 0 is none. */
  wait: string
  unit: 'h' | 'd'
}

const fromStage = (s: Stage): StageForm => {
  const seconds = durationSeconds(s.promoteAfter)
  const days = seconds > 0 && seconds % 86400 === 0
  return {
    name: s.name, environment: s.environment, path: s.path ?? '', required: Boolean(s.approval?.required), groups: s.approval?.groups ?? [],
    wait: seconds > 0 ? String(days ? seconds / 86400 : Math.ceil(seconds / 3600)) : '', unit: days || seconds === 0 ? 'd' : 'h',
  }
}

/** The wait of a stage as a Go duration, or nothing. */
const promoteAfter = (s: StageForm): string | undefined => {
  const n = Number(s.wait)
  return Number.isFinite(n) && n > 0 ? `${Math.round(n * (s.unit === 'd' ? 24 : 1))}h` : undefined
}

/** The check interval of a pipeline as the number of minutes the form shows. */
const minutesOf = (duration?: string): string => {
  const total = durationSeconds(duration)
  return total ? String(Math.round((total / 60) * 100) / 100) : ''
}

/** The folder of an application of the configuration repository that a path belongs to, or nothing. */
const serviceOf = (path?: string) => /^projects\/[^/]+\/apps\/[^/]+/.exec(path ?? '')?.[0] ?? ''

/** Creates a pipeline of an application managed by ProaCD, or changes how it promotes and the stages it goes through. */
export function PipelineDialog({ pipeline, project: initialProject, onClose }: Props) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const spec = pipeline?.spec
  const editing = pipeline !== undefined

  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const accounts = useQuery({ queryKey: ['users'], queryFn: api.users, enabled: Boolean(me.data?.admin), retry: false })

  const [name, setName] = useState(pipeline?.metadata.name ?? '')
  const [projectChoice, setProjectChoice] = useState(pipeline ? (spec?.project ?? '') : (initialProject ?? ''))
  const [strategy, setStrategy] = useState<'Commit' | 'PullRequest'>(spec?.strategy ?? 'Commit')
  // The token of the Git host is never sent back: only whether the pipeline has one.
  const hasToken = Boolean(spec?.pullRequest?.secretRef)
  const [forgeToken, setForgeToken] = useState('')
  const [removeToken, setRemoveToken] = useState(false)
  const [stages, setStages] = useState<StageForm[]>((spec?.stages ?? []).map(fromStage))
  const [images, setImages] = useState<ImageForm[]>((spec?.images ?? []).map(fromImage))
  const [interval, setCheckInterval] = useState(minutesOf(spec?.imageCheckInterval))
  const [serviceChoice, setService] = useState(serviceOf(spec?.stages[0]?.path))
  const [confirmDelete, setConfirmDelete] = useState(false)

  const manageable = manageableProjects(projects.data, me.data)
  const chosen = projectChoice || (manageable.length === 1 ? projectKey(manageable[0]) : '')
  const project = (projects.data ?? []).find((p) => projectKey(p) === chosen)

  const config = useQuery({ queryKey: ['config-repository'], queryFn: api.configRepository })
  const applications = useQuery({ queryKey: ['applications'], queryFn: api.applications, enabled: Boolean(config.data?.connected) })

  // Only what ProaCD manages is promoted: the applications of the project in the configuration repository.
  const own = (applications.data ?? []).filter((a) => a.spec.project === project?.metadata.name && a.spec.source.values?.repository === config.data?.name)

  const services = [...new Set(own.map((a) => serviceOf(a.spec.source.values?.path)).filter(Boolean))].sort()
  const service = withCurrent(services, serviceOf(spec?.stages[0]?.path) || undefined).includes(serviceChoice) ? serviceChoice : ''
  const environmentsOf = (dir: string) => own.filter((a) => serviceOf(a.spec.source.values?.path) === dir).map((a) => a.spec.environment ?? '').filter(Boolean)
  const chooseService = (dir: string) => {
    setService(dir)
    setStages([...new Set(environmentsOf(dir))].sort((a, b) => environmentRank(a) - environmentRank(b) || a.localeCompare(b))
      .map((e) => ({ name: e, environment: e, path: '', required: environmentRank(e) === environmentRank('prod'), groups: [], wait: '', unit: 'd' })))
    if (!name) setName(dir.slice(dir.lastIndexOf('/') + 1))
  }
  const groupNames = [...new Set([
    ...(accounts.data ?? []).flatMap((u) => u.groups),
    ...(projects.data ?? []).flatMap((p) => (p.spec.roles ?? []).flatMap((r) => r.groups ?? [])),
  ])].sort()

  const setStage = (i: number, patch: Partial<StageForm>) => setStages(stages.map((s, j) => (j === i ? { ...s, ...patch } : s)))
  const move = (i: number, by: number) => {
    const next = [...stages]
    ;[next[i], next[i + by]] = [next[i + by], next[i]]
    setStages(next)
  }
  const addStage = () => {
    const free = environmentsOf(service).find((e) => !stages.some((s) => s.environment === e)) ?? ''
    setStages([...stages, { name: free, environment: free, path: '', required: false, groups: [], wait: '', unit: 'd' }])
  }

  const body = () => ({
    spec: {
      // What this form does not edit stays as it is.
      ...spec,
      project: project?.metadata.name ?? '',
      repository: config.data?.name ?? spec?.repository ?? '',
      strategy,
      images: images.length > 0 ? images.map((f) => ({
        ...f.image,
        name: f.image.name.trim(),
        repository: f.image.repository.trim(),
        write: { ...f.image.write, key: f.image.write.key.trim() },
      })) : undefined,
      // An untouched field keeps what was written in a manifest, such as 90s.
      imageCheckInterval: interval === minutesOf(spec?.imageCheckInterval) ? spec?.imageCheckInterval : interval ? `${interval}m` : undefined,
      stages: stages.map((s, i) => ({
        // requireHealthy and anything else of a stage that this form does not show stays as it was.
        ...spec?.stages.find((o) => o.name === s.name),
        name: s.name.trim(),
        environment: s.environment,
        path: `${service}/${s.environment}/release.yaml`,
        approval: s.required || s.groups.length > 0 ? { required: s.required, groups: s.groups } : undefined,
        // The first stage receives no promotion, so it has no wait.
        promoteAfter: i > 0 ? promoteAfter(s) : undefined,
      })),
    },
    resourceVersion: pipeline?.metadata.resourceVersion,
    pullRequestToken: strategy === 'PullRequest' && forgeToken.trim() ? forgeToken.trim() : undefined,
    removePullRequestToken: hasToken && removeToken && !forgeToken.trim() ? true : undefined,
    imageCredentials: images.some((f) => f.password)
      ? Object.fromEntries(images.filter((f) => f.password).map((f) => [f.image.name.trim(), { username: f.username.trim(), password: f.password }]))
      : undefined,
    removeImageCredentials: images.some((f) => f.removeCredential) ? images.filter((f) => f.removeCredential).map((f) => f.image.name.trim()) : undefined,
  })
  const done = (message: string) => {
    void qc.invalidateQueries({ queryKey: ['pipelines'] })
    toast(message)
    onClose()
  }
  const save = useMutation({
    mutationFn: () => pipeline
      ? api.updatePipeline(pipeline.metadata.namespace, pipeline.metadata.name, body())
      : api.createPipeline(projectNamespace(me.data, project?.metadata.name ?? ''), { ...body(), name: name.trim() }),
    onSuccess: (saved) => done(t(editing ? 'pipelines.form.saved' : 'pipelines.form.created', { name: saved.metadata.name })),
  })
  const remove = useMutation({
    mutationFn: () => api.deletePipeline(pipeline!.metadata.namespace, pipeline!.metadata.name),
    onSuccess: () => done(t('pipelines.form.deleted', { name: pipeline!.metadata.name })),
  })

  if (confirmDelete && pipeline) {
    return (
    <Dialog
      title={t('pipelines.form.deleteTitle', { name: pipeline.metadata.name })} onClose={() => setConfirmDelete(false)}
      onSubmit={() => remove.mutate()} submitLabel={t('common.delete')} danger busy={remove.isPending} error={remove.error}
    >
      <p className="muted">{t('pipelines.form.deleteText')}</p>
    </Dialog>
  )
}

const noStages = stages.length === 0

return (
    <Dialog
      wide busy={save.isPending} error={save.error} onClose={onClose} onSubmit={() => { if (!noStages && service) save.mutate() }}
      title={pipeline ? t('pipelines.form.editTitle', { name: pipeline.metadata.name }) : t('pipelines.form.newTitle')}
      submitLabel={pipeline ? t('common.save') : t('pipelines.form.create')}
      extra={pipeline && (
        <button type="button" className="btn btn--small" onClick={() => setConfirmDelete(true)}><Icon name="trash" size={15} />{t('pipelines.form.delete')}</button>
      )}
    >
      {!editing && (
        <label className="field">
          <span>{t('pipelines.form.name')}</span>
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={63} pattern="[a-z0-9]([\-a-z0-9]*[a-z0-9])?" autoCapitalize="none" spellCheck={false} />
          <small className="muted">{t('pipelines.form.nameHint')}</small>
        </label>
      )}
      <div className="field">
        <span>{t('pipelines.form.project')}</span>
        <SelectInput
          label={t('pipelines.form.project')} value={chosen} onChange={setProjectChoice} required disabled={editing}
          placeholder={t('pipelines.form.chooseProject')} icon={<Icon name="folder" size={15} />}
          options={manageable.map((p) => ({ value: projectKey(p), label: p.metadata.name }))}
        />
        {!editing && manageable.length === 0 && !projects.isLoading && <small className="muted">{t('pipelines.form.noProject')}</small>}
      </div>

      <div className="field">
        <span>{t('managed.service')}</span>
        <SelectInput
          label={t('managed.service')} value={service} onChange={chooseService} required disabled={!project}
          placeholder={t('managed.chooseService')} options={withCurrent(services, service || undefined).map((d) => ({ value: d, label: d.slice(d.lastIndexOf('/') + 1) }))}
        />
        <small className="muted">
          {t(config.data && !config.data.connected ? 'pipelines.form.noConfig' : project && services.length === 0 ? 'managed.noService' : 'managed.serviceHint')}
        </small>
      </div>

      <div className="field">
        <span>{t('pipelines.form.strategy')}</span>
        <SelectInput
          label={t('pipelines.form.strategy')} value={strategy} onChange={(v) => setStrategy(v as 'Commit' | 'PullRequest')}
          options={[{ value: 'Commit', label: t('pipelines.form.strategyCommit') }, { value: 'PullRequest', label: t('pipelines.form.strategyPullRequest') }]}
        />
        <small className="muted">{t(strategy === 'Commit' ? 'pipelines.form.strategyCommitHint' : 'pipelines.form.strategyPullRequestHint')}</small>
      </div>

      {strategy === 'PullRequest' && (
        <div className="field">
          <label htmlFor="forge-token">{t('pipelines.form.forgeToken')}</label>
          <input
            id="forge-token" type="password" value={forgeToken} onChange={(e) => setForgeToken(e.target.value)}
            autoComplete="new-password" spellCheck={false} maxLength={2048}
            placeholder={hasToken && !removeToken ? t('pipelines.form.forgeTokenKept') : ''}
          />
          <small className="muted">{t('pipelines.form.forgeTokenHint')}</small>
          {hasToken && (
            <label className="check">
              <input type="checkbox" checked={removeToken} onChange={(e) => setRemoveToken(e.target.checked)} />
              <span>{t('pipelines.form.forgeTokenRemove')}</span>
            </label>
          )}
        </div>
      )}

      <ImagesField value={images} onChange={setImages} />
      {images.length > 0 && (
        <label className="field">
          <span>{t('pipelines.images.interval')}</span>
          <input type="number" min={1} step="any" inputMode="decimal" value={interval} placeholder="2" onChange={(e) => setCheckInterval(e.target.value)} />
          <small className="muted">{t('pipelines.images.intervalHint')}</small>
        </label>
      )}

      <div className="field">
        <span>{t('pipelines.form.stages')}</span>
        <small className="muted">{t('pipelines.form.stagesHint')}</small>
        {noStages && <p className="muted">{t('pipelines.form.noStages')}</p>}
        {stages.map((s, i) => (
          <fieldset key={i} className="rolebox">
            <legend className="sr-only">{s.name || t('pipelines.form.stage', { n: i + 1 })}</legend>
            <div className="rolebox__head">
              <input aria-label={t('pipelines.form.stageName')} placeholder={t('pipelines.form.stageName')} value={s.name} required maxLength={63} autoCapitalize="none" spellCheck={false} onChange={(e) => setStage(i, { name: e.target.value })} />
              <button type="button" className="icon-tab" data-tip={t('pipelines.form.moveUp')} aria-label={`${t('pipelines.form.moveUp')}: ${s.name}`} disabled={i === 0} onClick={() => move(i, -1)}><Icon name="up" size={14} /></button>
              <button type="button" className="icon-tab" data-tip={t('pipelines.form.moveDown')} aria-label={`${t('pipelines.form.moveDown')}: ${s.name}`} disabled={i === stages.length - 1} onClick={() => move(i, 1)}><Icon name="down" size={14} /></button>
              <button type="button" className="icon-tab" data-tip={t('pipelines.form.removeStage')} aria-label={`${t('pipelines.form.removeStage')}: ${s.name}`} onClick={() => setStages(stages.filter((_, j) => j !== i))}><Icon name="trash" size={14} /></button>
            </div>
            <div className="field">
              <span>{t('pipelines.form.environment')}</span>
              <SelectInput
                label={`${t('pipelines.form.environment')} ${s.name}`} value={s.environment} onChange={(v) => setStage(i, { environment: v })} required
                placeholder={t('pipelines.form.chooseEnvironment')} icon={<Icon name="layers" size={15} />}
                options={withCurrent(environmentsOf(service), s.environment || undefined).map((e) => ({ value: e, label: e }))}
              />
            </div>
            {i > 0 && (
              <div className="field">
                <span>{t('pipelines.form.wait')}</span>
                <span className="waitrow">
                  <input
                    type="number" min={0} step={1} inputMode="numeric" value={s.wait} placeholder="0"
                    aria-label={`${t('pipelines.form.wait')} ${s.name}`} onChange={(e) => setStage(i, { wait: e.target.value })}
                  />
                  <select value={s.unit} aria-label={`${t('pipelines.form.waitUnit')} ${s.name}`} onChange={(e) => setStage(i, { unit: e.target.value as 'h' | 'd' })}>
                    <option value="h">{t('pipelines.form.waitUnitHours')}</option>
                    <option value="d">{t('pipelines.form.waitUnitDays')}</option>
                  </select>
                </span>
                <small className="muted">{t('pipelines.form.waitHint')}</small>
              </div>
            )}
            <label className="check">
              <input type="checkbox" checked={s.required} onChange={(e) => setStage(i, { required: e.target.checked })} />
              <span>{t('pipelines.form.approval')}<small className="muted"> {t('pipelines.form.approvalHint')}</small></span>
            </label>
            {(s.required || s.groups.length > 0) && (
              <div className="field">
                <span>{t('pipelines.form.approvers')}</span>
                <ChipsInput value={s.groups} onChange={(groups) => setStage(i, { groups })} label={`${t('pipelines.form.approvers')} ${s.name}`} placeholder={t('pipelines.form.approversPlaceholder')} suggestions={groupNames} />
              </div>
            )}
          </fieldset>
        ))}
        <div className="destrow">
          <button type="button" className="btn btn--small addbtn" onClick={addStage} disabled={!service || environmentsOf(service).every((e) => stages.some((s) => s.environment === e))}>
            <Icon name="plus" size={14} />{t('pipelines.form.addStage')}
          </button>
        </div>
      </div>
    </Dialog>
  )
}
