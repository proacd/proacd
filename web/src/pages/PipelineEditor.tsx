import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { manageableProjects, projectKey, projectNamespace, withCurrent } from '../manageable'
import { durationSeconds } from '../format'
import { environmentRank } from '../units'
import type { Pipeline, Stage } from '../types'
import { Dialog } from '../components/Dialog'
import { Page } from '../components/Page'
import { Empty, ErrorBox, Loading } from '../components/State'
import { Icon } from '../components/Icon'
import { fromImage, ImagesField, type ImageForm } from '../components/ImagesField'
import { SelectInput } from '../components/SelectInput'
import { StageFlow, type StageForm } from '../components/StageFlow'
import { useToast } from '../components/Toast'

interface Props {
  /** The pipeline being edited; without it the form creates one. */
  pipeline?: Pipeline
  /** The project to start with, as "namespace/name", when creating. */
  project?: string
  /** Leaves the form: after saving or deleting, and on cancel. */
  onClose: () => void
}

const fromStage = (s: Stage): StageForm => {
  const seconds = durationSeconds(s.promoteAfter)
  const days = seconds > 0 && seconds % 86400 === 0
  return {
    name: s.name, environment: s.environment, path: s.path ?? '', required: Boolean(s.approval?.required), groups: s.approval?.groups ?? [], createTag: s.createTag,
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
export function PipelineForm({ pipeline: current, project: initialProject, onClose }: Props) {
  // What is being edited is what was opened: a later answer of the hub must not slip under the fields.
  const [pipeline] = useState(current)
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
  const repositories = useQuery({ queryKey: ['repositories'], queryFn: api.repositories })
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [incomplete, setIncomplete] = useState<number>()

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
  // The images the service runs, to choose the one that names a release tag.
  const running = [...new Set([
    ...images.map((f) => f.image.repository.trim()),
    ...own.filter((a) => serviceOf(a.spec.source.values?.path) === service).flatMap((a) => (a.status?.images ?? []).map((x) => x.split('@')[0].replace(/:[^:/]*$/, ''))),
  ].filter(Boolean))].sort()
  const codeRepositories = (repositories.data ?? []).filter((r) => (!r.type || r.type === 'git') && r.name !== config.data?.name).map((r) => r.name)
  const setTag = (i: number, createTag?: StageForm['createTag']) => setStages(stages.map((s, j) => (j === i ? { ...s, createTag } : s)))
  const groupNames = [...new Set([
    ...(accounts.data ?? []).flatMap((u) => u.groups),
    ...(projects.data ?? []).flatMap((p) => (p.spec.roles ?? []).flatMap((r) => r.groups ?? [])),
  ])].sort()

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
        // A tag is created on approval, so only a promotion that is approved has one.
        createTag: i > 0 && s.required && s.createTag?.repository ? { repository: s.createTag.repository, image: s.createTag.image.trim() } : undefined,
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

const noStages = stages.length === 0

  const title = pipeline ? t('pipelines.form.editTitle', { name: pipeline.metadata.name }) : t('pipelines.form.newTitle')
  const submit = () => {
    // A stage that is not open in the drawing has no field to complain in: it is opened instead.
    const missing = stages.findIndex((s) => !s.name.trim() || !s.environment)
    setIncomplete(missing < 0 ? undefined : missing)
    if (!noStages && service && missing < 0) save.mutate()
  }

  return (
    <>
    <form className="pipeform" aria-label={title} onSubmit={(e) => { e.preventDefault(); if (!save.isPending) submit() }}>
        <div className="panel pipeform__app">
      {!editing && (
        <label className="field">
          <span>{t('pipelines.form.name')}</span>
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={63} pattern="[a-z0-9]([\-a-z0-9]*[a-z0-9])?" autoCapitalize="none" spellCheck={false} />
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
        {(config.data && !config.data.connected) || (project && applications.data && services.length === 0) ? (
          <small className="muted">{t(config.data?.connected ? 'managed.noService' : 'pipelines.form.noConfig')}</small>
        ) : null}
      </div>
        </div>
        <section className="panel">
          <div className="panel__head"><h2 className="panel__title">{t('pipelines.form.stages')}</h2></div>
          <div className="panel__body pipeform__body">
      <div className="field">
        <small className="muted">{t('pipelines.form.stagesHint')}</small>
        {noStages && <p className="muted">{t('pipelines.form.noStages')}</p>}
        {incomplete !== undefined && <p className="muted" role="alert">{t('pipelines.flow.incomplete', { n: incomplete + 1 })}</p>}
        <StageFlow
          stages={stages} onChange={(next) => { setIncomplete(undefined); setStages(next) }} environments={environmentsOf(service)} groupNames={groupNames}
          ready={Boolean(service)} focus={incomplete}
        />
      </div>
      {stages.some((s, i) => i > 0 && s.required) && (
        <fieldset className="field field--group">
          <legend>{t('pipelines.tag.title')}</legend>
          <small className="muted">{t('pipelines.tag.hint')}</small>
          <datalist id="tag-images">{running.map((x) => <option key={x} value={x} />)}</datalist>
          {stages.map((s, i) => i > 0 && s.required && (
            <div key={i} className="field">
              <label className="check">
                <input type="checkbox" checked={Boolean(s.createTag)} onChange={(e) => setTag(i, e.target.checked ? { repository: '', image: running[0] ?? '' } : undefined)} />
                <span>{t('pipelines.tag.create', { stage: s.name })}</span>
              </label>
              {s.createTag && (
                <div className="fields fields--2">
                  <div className="field">
                    <span>{t('pipelines.tag.repository')}</span>
                    <SelectInput label={t('pipelines.tag.repository')} value={s.createTag.repository} required
                      onChange={(v) => setTag(i, { ...s.createTag!, repository: v })} placeholder={t('pipelines.form.chooseRepository')}
                      options={codeRepositories.map((r) => ({ value: r, label: r }))} />
                  </div>
                  <label className="field">
                    <span>{t('pipelines.tag.image')}</span>
                    <input list="tag-images" value={s.createTag.image} required spellCheck={false} autoCapitalize="none"
                      onChange={(e) => setTag(i, { ...s.createTag!, image: e.target.value })} />
                  </label>
                </div>
              )}
            </div>
          ))}
        </fieldset>
      )}
          </div>
        </section>
        {/* A required field kept closed could not say what it misses. */}
        <details className="panel pipeform__more" onInvalidCapture={(e) => { e.currentTarget.open = true }}>
          <summary>
            <strong>{t('pipelines.form.advanced')}</strong>{' '}
            <span className="muted">
              {t(strategy === 'Commit' ? 'pipelines.form.strategyCommit' : 'pipelines.form.strategyPullRequest')}
              {images.length > 0 && ` · ${t('pipelines.form.watched', { count: images.length })}`}
            </span>
          </summary>
          <div className="panel__body pipeform__body">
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
          </div>
        </details>
        {save.isError && <ErrorBox error={save.error} />}
        <div className="panel savebar pipeform__bar">
          {pipeline && (
            <button type="button" className="btn btn--small" onClick={() => setConfirmDelete(true)}><Icon name="trash" size={15} />{t('pipelines.form.delete')}</button>
          )}
          <div className="savebar__actions pipeform__actions">
            <button type="button" className="btn" onClick={onClose}>{t('common.cancel')}</button>
            <button type="submit" className="btn btn--primary" disabled={save.isPending} aria-busy={save.isPending}>
              {pipeline ? t('common.save') : t('pipelines.form.create')}
            </button>
          </div>
        </div>
    </form>
      {/* Outside the form: a form cannot hold another. */}
      {confirmDelete && pipeline && (
        <Dialog
          title={t('pipelines.form.deleteTitle', { name: pipeline.metadata.name })} onClose={() => setConfirmDelete(false)}
          onSubmit={() => remove.mutate()} submitLabel={t('common.delete')} danger busy={remove.isPending} error={remove.error}
        >
          <p className="muted">{t('pipelines.form.deleteText')}</p>
        </Dialog>
      )}
    </>
  )
}

/** The screen of one pipeline, new or existing. */
export function PipelineEditor() {
  const { t } = useTranslation()
  const { namespace, name } = useParams()
  const [search] = useSearchParams()
  const navigate = useNavigate()
  const from = (useLocation().state as { from?: string } | null)?.from ?? '/pipelines'
  const editing = name !== undefined
  const q = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines, enabled: editing })
  const pipeline = q.data?.find((p) => p.metadata.namespace === namespace && p.metadata.name === name)
  const title = editing ? t('pipelines.form.editTitle', { name }) : t('pipelines.form.newTitle')

  return (
    <Page eyebrow={t('pipelines.title')} title={title} back={{ to: from, label: t('common.back') }}>
      {editing && q.isLoading && <Loading />}
      {editing && q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {editing && q.data && !pipeline && <div className="panel"><Empty title={t('pipelines.notFound')}>{null}</Empty></div>}
      {(!editing || pipeline) && (
        <PipelineForm key={`${namespace}/${name}`} pipeline={pipeline} project={search.get('project') ?? undefined} onClose={() => navigate(from)} />
      )}
    </Page>
  )
}
