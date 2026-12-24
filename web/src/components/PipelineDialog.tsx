import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { allows, manageableProjects, projectKey, projectNamespace, withCurrent } from '../manageable'
import { durationSeconds } from '../format'
import type { Pipeline, Stage } from '../types'
import { ChipsInput } from './ChipsInput'
import { Dialog } from './Dialog'
import { EnvironmentDialog } from './EnvironmentDialog'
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

/** The folder of a service of the configuration repository that a path belongs to, or nothing. */
const serviceOf = (path?: string) => /^projects\/[^/]+\/apps\/[^/]+/.exec(path ?? '')?.[0] ?? ''

/** Where an environment usually comes in a promotion, to order the stages proposed for a service. */
const rank = (environment: string) => {
  const found = ['dev', 'test', 'qa', 'stg', 'staging', 'hom', 'prod'].findIndex((n) => environment.includes(n))
  return found < 0 ? 5 : found
}

/** Creates a pipeline, or changes where it writes, how it promotes and the stages it goes through. */
export function PipelineDialog({ pipeline, project: initialProject, onClose }: Props) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const spec = pipeline?.spec
  const editing = pipeline !== undefined

  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const repositories = useQuery({ queryKey: ['repositories'], queryFn: api.repositories })
  const environments = useQuery({ queryKey: ['environments'], queryFn: api.environments })
  const accounts = useQuery({ queryKey: ['users'], queryFn: api.users, enabled: Boolean(me.data?.admin), retry: false })

  const [name, setName] = useState(pipeline?.metadata.name ?? '')
  const [projectChoice, setProjectChoice] = useState(pipeline ? (spec?.project ?? '') : (initialProject ?? ''))
  const [repository, setRepository] = useState(spec?.repository ?? '')
  const [branch, setBranch] = useState(spec?.branch ?? 'main')
  const [strategy, setStrategy] = useState<'Commit' | 'PullRequest'>(spec?.strategy ?? 'Commit')
  // The token of the Git host is never sent back: only whether the pipeline has one.
  const hasToken = Boolean(spec?.pullRequest?.secretRef)
  const [forgeToken, setForgeToken] = useState('')
  const [removeToken, setRemoveToken] = useState(false)
  const [layout, setLayout] = useState<'Directory' | 'File'>(spec?.layout ?? 'Directory')
  const [files, setFiles] = useState<string[]>(spec?.files ?? ['image.yaml'])
  const [stages, setStages] = useState<StageForm[]>((spec?.stages ?? []).map(fromStage))
  const [images, setImages] = useState<ImageForm[]>((spec?.images ?? []).map(fromImage))
  const [interval, setCheckInterval] = useState(minutesOf(spec?.imageCheckInterval))
  const [serviceChoice, setService] = useState(serviceOf(spec?.stages[0]?.path))
  const [newEnv, setNewEnv] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState(false)

  const manageable = manageableProjects(projects.data, me.data)
  const chosen = projectChoice || (manageable.length === 1 ? projectKey(manageable[0]) : '')
  const project = (projects.data ?? []).find((p) => projectKey(p) === chosen)

  const config = useQuery({ queryKey: ['config-repository'], queryFn: api.configRepository })
  const applications = useQuery({ queryKey: ['applications'], queryFn: api.applications, enabled: Boolean(config.data?.connected) })

  // The configuration repository is open to every project, whatever its list of repositories says.
  const repoOptions = withCurrent(
    (repositories.data ?? []).filter((r) => r.namespace === project?.metadata.namespace && (allows(project?.spec.sourceRepositories, r.name) || r.name === config.data?.name)).map((r) => r.name),
    spec?.repository,
  )
  const own = (applications.data ?? []).filter((a) => a.spec.project === project?.metadata.name && a.spec.source.repository === config.data?.name)
  // A project with services created by form starts from them.
  const preferred = own.length > 0 && config.data?.name && repoOptions.includes(config.data.name) ? config.data.name : (repoOptions[0] ?? '')
  const repoValue = repoOptions.includes(repository) ? repository : preferred
  const envNames = (environments.data ?? [])
    .filter((e) => e.spec.project === project?.metadata.name)
    .map((e) => e.metadata.name)
  // In the configuration repository a pipeline promotes one service: the version file of each environment.
  const managed = Boolean(config.data?.connected) && repoValue === config.data?.name
  const services = [...new Set(own.map((a) => serviceOf(a.spec.source.path)).filter(Boolean))].sort()
  const service = withCurrent(services, serviceOf(spec?.stages[0]?.path) || undefined).includes(serviceChoice) ? serviceChoice : ''
  const environmentsOf = (dir: string) => own.filter((a) => serviceOf(a.spec.source.path) === dir).map((a) => a.spec.environment ?? '').filter(Boolean)
  const chooseService = (dir: string) => {
    setService(dir)
    setStages([...new Set(environmentsOf(dir))].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
      .map((e) => ({ name: e, environment: e, path: '', required: rank(e) === rank('prod'), groups: [], wait: '', unit: 'd' })))
    if (!name) setName(dir.slice(dir.lastIndexOf('/') + 1))
  }
  const fileLayout = managed || layout === 'File'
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
  const addStage = () => setStages([...stages, { name: '', environment: envNames.find((e) => !stages.some((s) => s.environment === e)) ?? '', path: '', required: false, groups: [], wait: '', unit: 'd' }])

  const body = () => ({
    spec: {
      // What this form does not edit stays as it is.
      ...spec,
      project: project?.metadata.name ?? '',
      repository: repoValue,
      branch: branch.trim() || undefined,
      strategy: managed ? 'Commit' as const : strategy,
      layout: managed ? 'File' as const : layout,
      // A file is copied whole: there are no patterns to list.
      files: fileLayout ? undefined : files,
      images: images.length > 0 ? images.map((f) => ({
        ...f.image,
        name: f.image.name.trim(),
        repository: f.image.repository.trim(),
        write: { ...f.image.write, file: fileLayout ? undefined : f.image.write.file?.trim(), key: f.image.write.key.trim() },
      })) : undefined,
      // An untouched field keeps what was written in a manifest, such as 90s.
      imageCheckInterval: interval === minutesOf(spec?.imageCheckInterval) ? spec?.imageCheckInterval : interval ? `${interval}m` : undefined,
      stages: stages.map((s, i) => ({
        // requireHealthy and anything else of a stage that this form does not show stays as it was.
        ...spec?.stages.find((o) => o.name === s.name),
        name: s.name.trim(),
        environment: s.environment,
        path: managed ? `${service}/${s.environment}/release.yaml` : s.path.trim(),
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

  const noRepo = Boolean(project) && repoOptions.length === 0
  const noEnv = Boolean(project) && envNames.length === 0
  const noStages = stages.length === 0

  return (
    <>
      <Dialog
        wide busy={save.isPending} error={save.error} onClose={() => { if (!newEnv) onClose() }} onSubmit={() => { if (!noStages && !newEnv && (!managed || service)) save.mutate() }}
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

        <div className="fields fields--2">
          <div className="field">
            <span>{t('pipelines.form.repository')}</span>
            <SelectInput
              label={t('pipelines.form.repository')} value={repoValue} onChange={setRepository} required disabled={!project}
              placeholder={t('pipelines.form.chooseRepository')} options={repoOptions.map((r) => ({ value: r, label: r }))}
            />
            <small className="muted">{noRepo ? t('pipelines.form.noRepository') : t('pipelines.form.repositoryHint')}</small>
          </div>
          {managed ? (
            <div className="field">
              <span>{t('managed.service')}</span>
              <SelectInput
                label={t('managed.service')} value={service} onChange={chooseService} required disabled={!project}
                placeholder={t('managed.chooseService')} options={withCurrent(services, service || undefined).map((d) => ({ value: d, label: d.slice(d.lastIndexOf('/') + 1) }))}
              />
              <small className="muted">{t(project && services.length === 0 ? 'managed.noService' : 'managed.serviceHint')}</small>
            </div>
          ) : (
          <label className="field">
            <span>{t('pipelines.form.branch')}</span>
            <input value={branch} onChange={(e) => setBranch(e.target.value)} autoCapitalize="none" spellCheck={false} placeholder="main" />
            <small className="muted">{t('pipelines.form.branchHint')}</small>
          </label>
          )}
        </div>

        {!managed && (<>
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

        <div className="field">
          <span>{t('pipelines.form.layout')}</span>
          <SelectInput
            label={t('pipelines.form.layout')} value={layout} onChange={(v) => setLayout(v as 'Directory' | 'File')}
            options={[{ value: 'Directory', label: t('pipelines.form.layoutDirectory') }, { value: 'File', label: t('pipelines.form.layoutFile') }]}
          />
          <small className="muted">{t(layout === 'File' ? 'pipelines.form.layoutFileHint' : 'pipelines.form.layoutDirectoryHint')}</small>
        </div>

        </>)}

        {!fileLayout && (
          <div className="field">
            <span>{t('pipelines.form.files')}</span>
            <ChipsInput value={files} onChange={setFiles} label={t('pipelines.form.files')} placeholder={t('pipelines.form.filesPlaceholder')} suggestions={['image.yaml', 'values.yaml']} />
            <small className="muted">{t('pipelines.form.filesHint')}</small>
          </div>
        )}

        <ImagesField value={images} onChange={setImages} fileLayout={fileLayout} />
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
              {!managed && (
              <label className="field">
                <span>{t(layout === 'File' ? 'pipelines.form.stageFile' : 'pipelines.form.stageFolder')}</span>
                <input
                  value={s.path} onChange={(e) => setStage(i, { path: e.target.value })} required autoCapitalize="none" spellCheck={false}
                  aria-label={`${t(layout === 'File' ? 'pipelines.form.stageFile' : 'pipelines.form.stageFolder')} ${s.name}`}
                  placeholder={layout === 'File' ? `charts/app/values-${s.name || 'dev'}.yaml` : `envs/${s.name || 'dev'}`}
                />
                <small className="muted">{t(layout === 'File' ? 'pipelines.form.stageFileHint' : 'pipelines.form.stageFolderHint')}</small>
              </label>
              )}
              <div className="field">
                <span>{t('pipelines.form.environment')}</span>
                <SelectInput
                  label={`${t('pipelines.form.environment')} ${s.name}`} value={s.environment} onChange={(v) => setStage(i, { environment: v })} required
                  placeholder={t('pipelines.form.chooseEnvironment')} icon={<Icon name="layers" size={15} />}
                  options={withCurrent(managed ? environmentsOf(service) : envNames, s.environment || undefined).map((e) => ({ value: e, label: e }))}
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
            <button type="button" className="btn btn--small addbtn" onClick={addStage} disabled={!project}>
              <Icon name="plus" size={14} />{t('pipelines.form.addStage')}
            </button>
            <button type="button" className="btn btn--small addbtn" onClick={() => setNewEnv(true)} disabled={!project}>
              <Icon name="layers" size={14} />{t('pipelines.form.newEnvironment')}
            </button>
          </div>
          {noEnv && <small className="muted">{t('pipelines.form.noEnvironment')}</small>}
        </div>
      </Dialog>
      {newEnv && (
        <EnvironmentDialog
          project={chosen}
          onClose={() => setNewEnv(false)}
          onSaved={(e) => {
            // The environment just made goes to the first stage that has none, or to a new stage.
            const free = stages.findIndex((s) => !s.environment)
            if (free >= 0) setStage(free, { environment: e.metadata.name })
            else setStages([...stages, { name: e.metadata.name.replace(/^.*-/, '') || e.metadata.name, environment: e.metadata.name, path: '', required: false, groups: [], wait: '', unit: 'd' }])
          }}
        />
      )}
    </>
  )
}
