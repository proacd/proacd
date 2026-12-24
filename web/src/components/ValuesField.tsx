import { lazy, Suspense, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { kindOf, paramName, paramPath, removeParam, setParam, toParams, yamlError, type Kind, type Param } from '../yamlParams'
import { Icon } from './Icon'
import { Loading } from './State'

const CodeEditor = lazy(() => import('./CodeEditor'))

/** What a typed text is worth as a kind, or undefined while it is not one yet. */
const typed = (kind: Kind, text: string): Param['value'] | undefined => {
  if (kind === 'boolean') return text === 'true'
  if (kind === 'text') return text
  return text.trim() !== '' && Number.isFinite(Number(text)) ? Number(text) : undefined
}

/** Guesses the kind of a new value from what was typed. */
const guess = (text: string): Kind => (text === 'true' || text === 'false' ? 'boolean' : text !== '' && String(Number(text)) === text ? 'number' : 'text')

/** In a form, Enter in one of these fields must not save the whole form. */
const onEnter = (run?: () => void) => (e: React.KeyboardEvent) => {
  if (e.key !== 'Enter') return
  e.preventDefault()
  run?.()
}

/**
 * Edits YAML values in two ways: as a list of parameters and their values, for who does not want to write YAML, or
 * in a code editor. Both edit the same text, and changing a parameter keeps the comments of the rest.
 */
export function ValuesField({ label, value, onChange, hint, suggestions = [] }: {
  label: string
  value: string
  onChange: (v: string) => void
  hint?: string
  /** Names of parameters offered when adding one. */
  suggestions?: string[]
}) {
  const { t } = useTranslation()
  const [mode, setMode] = useState<'params' | 'yaml'>(() => (toParams(value) ? 'params' : 'yaml'))
  const params = toParams(value)
  const shown = params && mode === 'params' ? 'params' : 'yaml'
  const error = yamlError(value)

  return (
    <div className="field values" role="group" aria-label={label}>
      <div className="values__head">
        <span>{label}</span>
        <div className="tabs" role="group" aria-label={t('values.mode', { label })}>
          <button type="button" className="tab" aria-pressed={shown === 'params'} disabled={!params} onClick={() => setMode('params')}>{t('values.params')}</button>
          <button type="button" className="tab" aria-pressed={shown === 'yaml'} onClick={() => setMode('yaml')}>YAML</button>
        </div>
      </div>
      {shown === 'params'
        ? <Params label={label} params={params ?? []} text={value} onChange={onChange} suggestions={suggestions} />
        : (
          <Suspense fallback={<Loading />}>
            <CodeEditor value={value} onChange={onChange} label={label} />
          </Suspense>
        )}
      {error && <small className="values__error" role="alert">{t('values.invalid', { error })}</small>}
      {!error && !params && <small className="muted">{t('values.notObject')}</small>}
      {hint && <small className="muted">{hint}</small>}
    </div>
  )
}

function Params({ label, params, text, onChange, suggestions }: { label: string; params: Param[]; text: string; onChange: (v: string) => void; suggestions: string[] }) {
  const { t } = useTranslation()
  const [name, setName] = useState('')
  const [next, setNext] = useState('')
  const [problem, setProblem] = useState('')
  const listId = `params-${label.replace(/\W+/g, '-')}`
  const names = new Set(params.map((p) => paramName(p.path)))

  const add = () => {
    const path = paramPath(name.trim())
    if (!name.trim() || path.length === 0 || path.some((k) => k === '')) return setProblem(t('values.badName'))
    if (names.has(paramName(path))) return setProblem(t('values.exists', { name: name.trim() }))
    try {
      onChange(setParam(text, path, typed(guess(next), next) ?? next))
    } catch {
      return setProblem(t('values.cannotAdd'))
    }
    setName('')
    setNext('')
    setProblem('')
  }

  return (
    <div className="params">
      {params.length === 0 && <p className="muted params__none">{t('values.none')}</p>}
      {params.map((p) => (
        <Row key={paramName(p.path)} param={p} onValue={(v) => onChange(setParam(text, p.path, v))} onRemove={() => onChange(removeParam(text, p.path))} />
      ))}
      <div className="params__row params__row--add">
        <input
          aria-label={t('values.newName', { label })} placeholder={t('values.namePlaceholder')} value={name} list={listId}
          autoCapitalize="none" spellCheck={false} onKeyDown={onEnter(add)}
          // What was typed and not added would be lost on saving: the form says so instead.
          ref={(el) => el?.setCustomValidity(name.trim() ? t('values.pending') : '')}
          onChange={(e) => { setName(e.target.value); setProblem('') }}
        />
        <datalist id={listId}>{suggestions.filter((s) => !names.has(s)).map((s) => <option key={s} value={s} />)}</datalist>
        <input aria-label={t('values.newValue', { label })} placeholder={t('values.value')} value={next} autoCapitalize="none" spellCheck={false} onKeyDown={onEnter(add)} onChange={(e) => setNext(e.target.value)} />
        <button type="button" className="btn btn--small" onClick={add} disabled={!name.trim()}><Icon name="plus" size={14} />{t('values.add')}</button>
      </div>
      {problem && <small className="values__error" role="alert">{problem}</small>}
      <small className="muted">{t('values.nameHint')}</small>
    </div>
  )
}

function Row({ param, onValue, onRemove }: { param: Param; onValue: (v: Param['value']) => void; onRemove: () => void }) {
  const { t } = useTranslation()
  const name = paramName(param.path)
  const [kind, setKind] = useState<Kind>(kindOf(param.value))
  // What is being typed: a number is not one while it is half written.
  const [draft, setDraft] = useState(param.value === null ? '' : String(param.value))

  const type = (next: Kind) => {
    setKind(next)
    const text = next === 'boolean' ? String(draft === 'true') : next === 'number' && typed('number', draft) === undefined ? '0' : draft
    setDraft(text)
    onValue(typed(next, text) ?? text)
  }
  const change = (text: string) => {
    setDraft(text)
    const v = typed(kind, text)
    if (v !== undefined) onValue(v)
  }

  return (
    <div className="params__row">
      <span className="params__name mono" title={name}>{name}</span>
      {param.empty ? (
        <span className="muted params__empty">{t('values.empty', { value: param.empty })}</span>
      ) : kind === 'boolean' ? (
        <select aria-label={name} value={draft} onChange={(e) => change(e.target.value)}>
          <option value="true">true</option>
          <option value="false">false</option>
        </select>
      ) : (
        <input
          aria-label={name} value={draft} onChange={(e) => change(e.target.value)} onKeyDown={onEnter()}
          inputMode={kind === 'number' ? 'decimal' : undefined} required={kind === 'number'} pattern={kind === 'number' ? '\\s*-?[0-9]*\\.?[0-9]+\\s*' : undefined}
          autoCapitalize="none" spellCheck={false}
        />
      )}
      {param.empty ? <span /> : (
        <select aria-label={t('values.typeOf', { name })} value={kind} onChange={(e) => type(e.target.value as Kind)}>
          <option value="text">{t('values.text')}</option>
          <option value="number">{t('values.number')}</option>
          <option value="boolean">{t('values.boolean')}</option>
        </select>
      )}
      <button type="button" className="icon-tab" data-tip={t('values.remove')} aria-label={`${t('values.remove')}: ${name}`} onClick={onRemove}><Icon name="trash" size={14} /></button>
    </div>
  )
}
