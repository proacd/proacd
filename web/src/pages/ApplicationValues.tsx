import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { lazy, Suspense, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useParams } from 'react-router-dom'
import { api } from '../api'
import { EnvironmentSwitch } from '../components/EnvironmentSwitch'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { onEnter, SettingInput } from '../components/SettingInput'
import { ErrorBox, Loading } from '../components/State'
import { useToast } from '../components/Toast'
import { add, change, differences, humanName, inList, remove, scopeOf, setScope, settingsOf, type Scope, type Setting } from '../settings'
import type { Application, ServiceValues } from '../types'
import { appKey, buildUnits, environmentLabel } from '../units'
import { paramName, paramPath, setParam, toParams, yamlError, type Param } from '../yamlParams'

const CodeEditor = lazy(() => import('../components/CodeEditor'))

/** The settings of a managed application in one environment, as a form. Saving is one commit. */
export function ApplicationValues() {
  const { namespace = '', name = '' } = useParams()
  const { t } = useTranslation()
  const app = useQuery({ queryKey: ['application', namespace, name], queryFn: () => api.application(namespace, name) })
  const applications = useQuery({ queryKey: ['applications'], queryFn: api.applications })
  const pipelines = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines })
  const config = useQuery({ queryKey: ['config-repository'], queryFn: api.configRepository })
  // Read once: looking again would throw away what is being typed.
  const values = useQuery({ queryKey: ['values', namespace, name], queryFn: () => api.values(namespace, name), gcTime: 0, staleTime: Infinity, refetchOnWindowFocus: false, refetchInterval: false })
  const back = { to: `/applications/${namespace}/${name}`, label: name }
  const a = app.data

  if (app.isError) return <Page title={name} back={back}><ErrorBox error={app.error} /></Page>
  // The form shows at once, empty, and is filled when the files arrive from Git.
  if (!a) return <Page eyebrow={t('settings.title')} title={name} back={back}><Waiting /></Page>
  const unit = buildUnits([a, ...(applications.data ?? []).filter((x) => appKey(x) !== appKey(a))], pipelines.data ?? [], config.data?.connected ? config.data.name : undefined)
    .find((u) => u.apps.some((x) => appKey(x) === appKey(a)))!
  const environment = environmentLabel(a)

  return (
    <Page eyebrow={t('settings.title')} title={unit.apps.length > 1 ? unit.name : a.metadata.name} back={back}
      badge={unit.apps.length > 1 && <EnvironmentSwitch apps={unit.apps} current={a} suffix="/values" />}>
      {values.isError && <ErrorBox error={values.error} onRetry={() => void values.refetch()} />}
      {values.isLoading && <Waiting environment={environment} />}
      {values.data && <Form key={appKey(a)} app={a} environment={environment} initial={values.data} />}
    </Page>
  )
}

/** The shape of the form while the files are read: nothing in it can be changed yet. */
function Waiting({ environment }: { environment?: string }) {
  const { t } = useTranslation()
  return (
    <div className="settings" aria-busy="true">
      <div className="settings__bar">
        <p className="muted" role="status">{t('settings.loading')}</p>
        <button type="button" className="btn btn--primary" disabled aria-busy="true">{t('common.loading')}</button>
      </div>
      <section className="panel">
        <div className="panel__head"><h2 className="panel__title">{t('settings.version')}</h2></div>
        <div className="panel__body">
          <label className="field">
            <span>{environment ? t('settings.tag', { environment }) : t('settings.version')}</span>
            <input disabled className="shimmer" />
          </label>
        </div>
      </section>
      <section className="panel">
        <div className="panel__head"><h2 className="panel__title">{t('settings.list')}</h2></div>
        <ul className="setlist" aria-hidden="true">
          {[0, 1, 2].map((i) => (
            <li key={i} className="setrow">
              <span className="shimmer shimmer--text" />
              <input disabled className="shimmer" />
              <input disabled className="shimmer" />
            </li>
          ))}
        </ul>
      </section>
    </div>
  )
}

function Form({ app, environment, initial }: { app: Application; environment: string; initial: ServiceValues }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const { namespace, name } = app.metadata
  const [saved, setSaved] = useState(initial)
  const [values, setValues] = useState(initial)
  const texts = [values.environment, values.release, values.common]
  // A file that is not a list of names and values can only be edited as text.
  const readable = texts.every((text) => toParams(text) !== null)
  const [asText, setAsText] = useState(false)
  const yaml = asText || !readable
  // Undoing and switching remount the fields, which keep what is being typed.
  const [version, setVersion] = useState(0)

  const save = useMutation({
    mutationFn: () => api.saveValues(namespace, name, values),
    onSuccess: (next) => {
      setSaved(next)
      setValues(next)
      toast(t('managed.saved'))
      qc.setQueryData(['values', namespace, name], next)
      void qc.invalidateQueries({ queryKey: ['application', namespace, name] })
    },
    onError: (e) => toast(e instanceof Error ? e.message : String(e), 'bad'),
  })

  const changes = differences(saved, values)
  const dirty = texts.join('\u0000') !== [saved.environment, saved.release, saved.common].join('\u0000')
  const release = new Map((toParams(values.release) ?? []).map((p) => [paramName(p.path), p.value]))
  const setRelease = (path: string[], v: Param['value']) => setValues((old) => ({ ...old, release: setParam(old.release, path, String(v)) }))
  const show = (v?: Param['value']) => (v === undefined ? t('settings.absent') : typeof v === 'boolean' ? t(v ? 'values.yes' : 'values.no') : String(v))

  return (
    <form className="settings" onSubmit={(e) => { e.preventDefault(); if (dirty && !save.isPending) save.mutate() }}>
      <div className="settings__bar">
        <p className="muted">{t('settings.intro', { environment })}</p>
        <button type="button" className="btn btn--small" disabled={!readable} aria-pressed={yaml} onClick={() => { setAsText(!yaml); setVersion((n) => n + 1) }}>
          {t(yaml ? 'settings.asForm' : 'settings.asYaml')}
        </button>
      </div>

      {yaml ? (
        <Suspense fallback={<Loading />}>
          {([['environment', t('managed.valuesEnvironment', { environment })], ['release', t('managed.valuesRelease')], ['common', t('managed.valuesCommon')]] as const).map(([key, label]) => (
            <section key={`${key}-${version}`} className="panel settings__yaml" aria-label={label}>
              <strong>{label}</strong>
              <CodeEditor label={label} value={values[key]} onChange={(v) => setValues((old) => ({ ...old, [key]: v }))} />
              {yamlError(values[key]) && <small className="values__error" role="alert">{t('values.invalid', { error: yamlError(values[key]) })}</small>}
            </section>
          ))}
        </Suspense>
      ) : (
        <div key={version} className="settings__sections">
          <section className="panel" aria-labelledby="version-title">
            <div className="panel__head"><h2 className="panel__title" id="version-title">{t('settings.version')}</h2></div>
            <div className="panel__body">
              <label className="field">
                <span>{t('settings.tag', { environment })}</span>
                <input value={String(release.get('image.tag') ?? '')} autoCapitalize="none" spellCheck={false} onKeyDown={onEnter()} onChange={(e) => setRelease(['image', 'tag'], e.target.value)} />
                <small className="muted">{t('settings.tagHint')}</small>
              </label>
              <details>
                <summary className="muted">{t('settings.advanced')}</summary>
                <label className="field">
                  <span>{t('settings.revision')}</span>
                  <input className="mono" value={String(release.get('templates.revision') ?? '')} spellCheck={false} onKeyDown={onEnter()} onChange={(e) => setRelease(['templates', 'revision'], e.target.value)} />
                </label>
              </details>
            </div>
          </section>

          <section className="panel" aria-labelledby="settings-title">
            <div className="panel__head"><h2 className="panel__title" id="settings-title">{t('settings.list')}</h2></div>
            <ul className="setlist">
              {settingsOf(values).map((s) => (
                <Row key={s.name} setting={s} environment={environment} show={show}
                  onValue={(v) => setValues((old) => change(old, settingsOf(old).find((x) => x.name === s.name) ?? s, v))}
                  onScope={(scope) => setValues((old) => setScope(old, s, scope))}
                  onRemove={() => setValues((old) => remove(old, s))} />
              ))}
              {settingsOf(values).length === 0 && <li className="muted setlist__none">{t('values.none')}</li>}
            </ul>
            <Add environment={environment} existing={settingsOf(values).map((s) => s.name)} onAdd={(n, v, scope) => setValues((old) => add(old, n, v, scope))} />
          </section>
        </div>
      )}

      {save.isError && <ErrorBox error={save.error} />}
      {dirty && (
        <div className="panel savebar" role="region" aria-label={t('settings.pending')}>
          <div className="savebar__what">
            <strong>{t('settings.pending')}</strong>
            <ul>
              {changes.map((c) => (
                <li key={c.name}>
                  <span className="mono">{c.name}</span>: {show(c.before)} → <strong>{show(c.after)}</strong>
                  {c.everywhere && <span className="chip chip--warn">{t('settings.everywhere')}</span>}
                </li>
              ))}
              {changes.length === 0 && <li className="muted">{t('settings.textOnly')}</li>}
            </ul>
          </div>
          <div className="savebar__actions">
            <button type="button" className="btn" disabled={save.isPending} onClick={() => { setValues(saved); setVersion((n) => n + 1) }}>{t('settings.discard')}</button>
            <button type="submit" className="btn btn--primary" disabled={save.isPending} aria-busy={save.isPending}>{t('common.save')}</button>
          </div>
        </div>
      )}
    </form>
  )
}

function Row({ setting: s, environment, show, onValue, onScope, onRemove }: {
  setting: Setting
  environment: string
  show: (v?: Param['value']) => string
  onValue: (v: Param['value']) => void
  onScope: (scope: Scope) => void
  onRemove: () => void
}) {
  const { t, i18n } = useTranslation()
  const known = `settings.known.${s.name.replace('.', '_')}`
  const title = i18n.exists(known) ? t(known) : humanName(s.name)
  const scope = scopeOf(s)
  const overrides = s.own !== undefined && s.common !== undefined
  const action = overrides ? t('settings.useGeneral') : scope === 'own' ? t('values.remove') : t('settings.removeAll')

  return (
    <li className={`setrow${scope === 'own' ? ' setrow--own' : ''}`}>
      <div className="setrow__what">
        <strong>{title}</strong>
        <span className="mono muted">{s.name}</span>
      </div>
      <div className="setrow__value">
        <SettingInput label={s.name} value={s.value} onChange={onValue} />
        {overrides && <small className="muted">{t('settings.general', { value: show(s.common) })}</small>}
      </div>
      <label className="setrow__scope">
        <span>{t('settings.appliesTo')}</span>
        <select aria-label={t('settings.scopeOf', { name: s.name })} value={scope} disabled={inList(s)} onChange={(e) => onScope(e.target.value as Scope)}>
          <option value="own">{t('settings.onlyHere', { environment })}</option>
          <option value="all">{t('settings.all')}</option>
        </select>
      </label>
      <button type="button" className="icon-tab" data-tip={action} aria-label={`${action}: ${s.name}`} onClick={onRemove}>
        <Icon name={overrides ? 'reset' : 'trash'} size={14} />
      </button>
    </li>
  )
}

function Add({ environment, existing, onAdd }: { environment: string; existing: string[]; onAdd: (name: string, value: Param['value'], scope: Scope) => void }) {
  const { t } = useTranslation()
  const [name, setName] = useState('')
  const [value, setValue] = useState('')
  const [scope, setScope] = useState<Scope>('own')
  const [problem, setProblem] = useState('')

  const submit = () => {
    const path = paramPath(name.trim())
    if (!name.trim() || path.some((k) => k === '')) return setProblem(t('values.badName'))
    if (existing.includes(paramName(path))) return setProblem(t('values.exists', { name: name.trim() }))
    try {
      onAdd(name.trim(), value === 'true' || value === 'false' ? value === 'true' : value !== '' && String(Number(value)) === value ? Number(value) : value, scope)
    } catch {
      return setProblem(t('values.cannotAdd'))
    }
    setName('')
    setValue('')
    setProblem('')
  }

  return (
    <div className="setadd">
      <strong>{t('settings.addTitle')}</strong>
      <div className="setadd__row">
        <label className="field"><span>{t('settings.name')}</span>
          <input value={name} placeholder={t('values.namePlaceholder')} autoCapitalize="none" spellCheck={false} onKeyDown={onEnter(submit)}
            // What was typed and not added would be lost on saving: the form says so instead.
            ref={(el) => el?.setCustomValidity(name.trim() ? t('values.pending') : '')}
            onChange={(e) => { setName(e.target.value); setProblem('') }} />
        </label>
        <label className="field"><span>{t('values.value')}</span>
          <input value={value} autoCapitalize="none" spellCheck={false} onKeyDown={onEnter(submit)} onChange={(e) => setValue(e.target.value)} />
        </label>
        <label className="setrow__scope"><span>{t('settings.appliesTo')}</span>
          <select value={scope} onChange={(e) => setScope(e.target.value as Scope)}>
            <option value="own">{t('settings.onlyHere', { environment })}</option>
            <option value="all">{t('settings.all')}</option>
          </select>
        </label>
        <button type="button" className="btn" disabled={!name.trim()} onClick={submit}><Icon name="plus" size={14} />{t('values.add')}</button>
      </div>
      {problem && <small className="values__error" role="alert">{problem}</small>}
      <small className="muted">{t('values.nameHint')}</small>
    </div>
  )
}
