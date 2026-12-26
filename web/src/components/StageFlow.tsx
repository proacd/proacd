import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { withCurrent } from '../manageable'
import { ChipsInput } from './ChipsInput'
import { Icon } from './Icon'
import { SelectInput } from './SelectInput'

export interface StageForm {
  createTag?: { repository: string; image: string }
  name: string
  environment: string
  path: string
  required: boolean
  groups: string[]
  /** The wait before promoting into the stage: a number of hours or days; empty or 0 is none. */
  wait: string
  unit: 'h' | 'd'
}

/** What of the drawing is being edited: an environment, or the rule to get into it. */
type Selection = { kind: 'stage' | 'rule'; i: number }

interface Props {
  stages: StageForm[]
  onChange: (stages: StageForm[]) => void
  /** The environments the application runs in. */
  environments: string[]
  groupNames: string[]
  /** An application was chosen: without one there is nowhere to sail to. */
  ready: boolean
  /** The stage to open, when saving found it incomplete. */
  focus?: number
}

/**
 * The stages of a pipeline as the route of a boat: a port for each environment and, on the way into each, the rule
 * that lets a new version through. The route can be rehearsed; nothing is promoted by doing it.
 */
export function StageFlow({ stages, onChange, environments, groupNames, ready, focus }: Props) {
  const { t } = useTranslation()
  const [chosen, setChosen] = useState<Selection>()
  // The stage whose wait was switched on: its field stays while it is emptied to type another number.
  const [timed, setTimed] = useState<number>()
  const dragged = useRef<{ environment: string } | { port: number }>(null)
  // The rehearsal: the port the boat is at, and what holds it there.
  const [at, setAt] = useState<number>()
  const [held, setHeld] = useState<'gate' | 'tide'>()
  useEffect(() => { setAt(undefined); setHeld(undefined) }, [stages])
  useEffect(() => {
    if (at === undefined || at >= stages.length - 1 || held === 'gate') return
    const next = stages[at + 1]
    const timer = setTimeout(() => {
      if (held === 'tide') {
        if (next.required) { setHeld('gate'); return }
      } else if (Number(next.wait) > 0) { setHeld('tide'); return } else if (next.required) { setHeld('gate'); return }
      setHeld(undefined)
      setAt(at + 1)
    }, held === 'tide' ? 1600 : 900)
    return () => clearTimeout(timer)
  }, [at, held, stages])
  useEffect(() => { if (focus !== undefined) setChosen({ kind: 'stage', i: focus }) }, [focus])

  // Nothing is open until something is clicked: the route is the screen.
  const sel = chosen && chosen.i < stages.length && !(chosen.kind === 'rule' && chosen.i === 0) ? chosen : undefined
  const s = sel && stages[sel.i]
  const root = useRef<HTMLDivElement>(null)
  const [place, setPlace] = useState({ left: 0, caret: 40 })
  // The balloon stands under what was clicked, as far as the width allows.
  useLayoutEffect(() => {
    const box = root.current
    const target = box?.querySelector('.sea [aria-pressed="true"]')
    const balloon = box?.querySelector<HTMLElement>('.balloon')
    if (!box || !target || !balloon) return
    const outer = box.getBoundingClientRect()
    const at = target.getBoundingClientRect()
    const x = at.left + at.width / 2 - outer.left
    const left = Math.max(0, Math.min(x - balloon.offsetWidth / 2, outer.width - balloon.offsetWidth))
    setPlace({ left, caret: x - left })
    balloon.scrollIntoView?.({ block: 'nearest' })
  }, [sel?.kind, sel?.i, stages])
  const set = (i: number, patch: Partial<StageForm>) => onChange(stages.map((x, j) => (j === i ? { ...x, ...patch } : x)))
  const move = (i: number, by: number) => {
    const next = [...stages]
    ;[next[i], next[i + by]] = [next[i + by], next[i]]
    onChange(next)
    setChosen({ kind: 'stage', i: i + by })
  }
  const free = environments.filter((e) => !stages.some((x) => x.environment === e))
  const add = (environment: string, i = stages.length) => {
    const next = [...stages]
    next.splice(i, 0, { name: environment, environment, path: '', required: false, groups: [], wait: '', unit: 'd' })
    onChange(next)
    setChosen(undefined)
  }
  /** What was dragged lands before the port it was dropped on, or at the end of the route. */
  const drop = (i: number) => {
    const what = dragged.current
    dragged.current = null
    if (!what) return
    if ('environment' in what) return add(what.environment, i)
    const next = [...stages]
    const [moved] = next.splice(what.port, 1)
    next.splice(Math.min(i, next.length), 0, moved)
    onChange(next)
    setChosen(undefined)
  }
  const narration = () => {
    if (at === undefined) return ''
    const next = stages[at + 1]
    if (!next) return t('pipelines.flow.arrived', { stage: label(stages[at], at) })
    const values = { stage: label(next, at + 1), time: waitOf(next), who: next.groups.join(', ') || t('pipelines.flow.anyone') }
    if (held === 'gate') return t('pipelines.flow.atGate', values)
    if (held === 'tide') return t('pipelines.flow.atTide', values)
    return t('pipelines.flow.sailing', { stage: label(stages[at], at) })
  }

  const label = (x: StageForm, i: number) => x.name || t('pipelines.form.stage', { n: i + 1 })
  const waitOf = (x: StageForm) => (Number(x.wait) > 0 ? t(x.unit === 'd' ? 'pipelines.flow.days' : 'pipelines.flow.hours', { count: Number(x.wait) }) : '')
  const rule = (x: StageForm) => {
    const parts = [waitOf(x) && t('pipelines.flow.wait', { time: waitOf(x) }), x.required && t('pipelines.flow.approval')].filter(Boolean)
    return parts.length ? parts.join(' · ') : t('pipelines.flow.auto')
  }
  /** The same rules in a sentence each, for who does not read drawings. */
  const sentence = (x: StageForm, i: number) => {
    if (i === 0) return t('pipelines.flow.first', { stage: label(x, i) })
    const values = { stage: label(x, i), prev: label(stages[i - 1], i - 1), time: waitOf(x), who: x.groups.join(', ') || t('pipelines.flow.anyone') }
    const kind = x.required ? 'Approval' : 'Auto'
    return t(`pipelines.flow.${waitOf(x) ? 'waited' : 'next'}${kind}`, values)
  }

  return (
    <div className="route" ref={root}>
      <div className="sea" onDragOver={(e) => e.preventDefault()} onDrop={() => drop(stages.length)}>
        {stages.length === 0 && <p className="sea__empty">{t('pipelines.flow.emptySea')}</p>}
        <ol className="route__track">
          {stages.map((x, i) => (
            <li key={i} className="route__item">
              {i > 0 && (
                <button
                  type="button" className={`route__rule${x.required ? ' route__rule--gate' : ''}${held && at === i - 1 ? ' route__rule--holding' : ''}`}
                  aria-pressed={sel?.kind === 'rule' && sel.i === i}
                  aria-label={t('pipelines.flow.ruleOf', { stage: label(x, i), rule: rule(x) })} onClick={() => setChosen({ kind: 'rule', i })}
                >
                  <Icon name={x.required ? 'lock' : waitOf(x) ? 'clock' : 'arrow'} size={18} />
                  <span>{rule(x)}</span>
                </button>
              )}
              <button
                type="button" className={`route__stage${at !== undefined && i <= at ? ' route__stage--reached' : ''}`} aria-pressed={sel?.kind === 'stage' && sel.i === i}
                aria-label={t('pipelines.flow.stageOf', { stage: label(x, i) })} onClick={() => setChosen({ kind: 'stage', i })}
                draggable onDragStart={() => { dragged.current = { port: i } }} onDrop={(e) => { e.stopPropagation(); drop(i) }}
              >
                <span className={`route__mark${at === i ? ' route__mark--boat' : ''}`}><Icon name={at === i ? 'boat' : 'anchor'} size={26} /></span>
                <strong>{label(x, i)}</strong>
                <span className="muted">{x.environment || t('pipelines.form.chooseEnvironment')}</span>
              </button>
            </li>
          ))}
        </ol>
      </div>

      {sel && s && (
        <fieldset
          className="rolebox balloon" style={{ marginLeft: place.left, ['--caret' as string]: `${place.caret}px` }}
          onKeyDown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); setChosen(undefined) } }}
        >
          <legend className="sr-only">{label(s, sel.i)}</legend>
          <button type="button" className="icon-tab balloon__close" aria-label={t('common.close')} onClick={() => setChosen(undefined)}><Icon name="x" size={14} /></button>
          {sel.kind === 'stage' ? (
            <>
              <div className="rolebox__head">
                <input aria-label={t('pipelines.form.stageName')} placeholder={t('pipelines.form.stageName')} value={s.name} maxLength={63} autoCapitalize="none" spellCheck={false} onChange={(e) => set(sel.i, { name: e.target.value })} />
                <button type="button" className="icon-tab route__left" data-tip={t('pipelines.form.moveUp')} aria-label={`${t('pipelines.form.moveUp')}: ${s.name}`} disabled={sel.i === 0} onClick={() => move(sel.i, -1)}><Icon name="back" size={14} /></button>
                <button type="button" className="icon-tab" data-tip={t('pipelines.form.moveDown')} aria-label={`${t('pipelines.form.moveDown')}: ${s.name}`} disabled={sel.i === stages.length - 1} onClick={() => move(sel.i, 1)}><Icon name="arrow" size={14} /></button>
                <button type="button" className="icon-tab" data-tip={t('pipelines.form.removeStage')} aria-label={`${t('pipelines.form.removeStage')}: ${s.name}`} onClick={() => { onChange(stages.filter((_, j) => j !== sel.i)); setChosen(undefined) }}><Icon name="trash" size={14} /></button>
              </div>
              <div className="field">
                <span>{t('pipelines.form.environment')}</span>
                <SelectInput
                  label={`${t('pipelines.form.environment')} ${s.name}`} value={s.environment} onChange={(v) => set(sel.i, { environment: v })} required
                  placeholder={t('pipelines.form.chooseEnvironment')} icon={<Icon name="layers" size={15} />}
                  options={withCurrent(environments, s.environment || undefined).map((e) => ({ value: e, label: e }))}
                />
              </div>
            </>
          ) : (
            <>
              <strong>{t('pipelines.flow.ruleTitle', { prev: label(stages[sel.i - 1], sel.i - 1), stage: label(s, sel.i) })}</strong>
              <div className="pieces" role="group" aria-label={t('pipelines.flow.pieces')}>
                <button type="button" className="piece" aria-pressed={!s.required && !(Number(s.wait) > 0)} onClick={() => { setTimed(undefined); set(sel.i, { required: false, groups: [], wait: '' }) }}>
                  <Icon name="arrow" size={18} /><strong>{t('pipelines.flow.free')}</strong>{' '}<small>{t('pipelines.flow.freeHint')}</small>
                </button>
                <button type="button" className="piece" aria-pressed={s.required} onClick={() => set(sel.i, { required: !s.required, groups: s.required ? [] : s.groups })}>
                  <Icon name="lock" size={18} /><strong>{t('pipelines.flow.approval')}</strong>{' '}<small>{t('pipelines.flow.approvalHint')}</small>
                </button>
                <button type="button" className="piece" aria-pressed={Number(s.wait) > 0} onClick={() => { const on = Number(s.wait) > 0; setTimed(on ? undefined : sel.i); set(sel.i, { wait: on ? '' : '1', unit: on ? s.unit : 'd' }) }}>
                  <Icon name="clock" size={18} /><strong>{t('pipelines.flow.tide')}</strong>{' '}<small>{t('pipelines.flow.tideHint')}</small>
                </button>
              </div>
              {(s.required || s.groups.length > 0) && (
                <div className="field">
                  <span>{t('pipelines.form.approvers')}</span>
                  <ChipsInput value={s.groups} onChange={(groups) => set(sel.i, { groups })} label={`${t('pipelines.form.approvers')} ${s.name}`} placeholder={t('pipelines.form.approversPlaceholder')} suggestions={groupNames} />
                </div>
              )}
              {(Number(s.wait) > 0 || timed === sel.i) && (
                <div className="field">
                  <span>{t('pipelines.form.wait')}</span>
                  <span className="waitrow">
                    <input
                      type="number" min={0} step={1} inputMode="numeric" value={s.wait} placeholder="0"
                      aria-label={`${t('pipelines.form.wait')} ${s.name}`} onChange={(e) => set(sel.i, { wait: e.target.value })}
                    />
                    <select value={s.unit} aria-label={`${t('pipelines.form.waitUnit')} ${s.name}`} onChange={(e) => set(sel.i, { unit: e.target.value as 'h' | 'd' })}>
                      <option value="h">{t('pipelines.form.waitUnitHours')}</option>
                      <option value="d">{t('pipelines.form.waitUnitDays')}</option>
                    </select>
                  </span>
                  <small className="muted">{t('pipelines.form.waitHint')}</small>
                </div>
              )}
            </>
          )}
        </fieldset>
      )}

      <div className="dock">
        <span className="muted">{t('pipelines.flow.dock')}</span>
        {free.map((e) => (
          <button key={e} type="button" className="dock__port" draggable onDragStart={() => { dragged.current = { environment: e } }} onClick={() => add(e)}
            aria-label={t('pipelines.flow.addPort', { environment: e })}>
            <Icon name="plus" size={14} />{e}
          </button>
        ))}
        {free.length === 0 && <span className="muted">{t(ready ? 'pipelines.flow.dockEmpty' : 'pipelines.flow.dockNoService')}</span>}
        <span className="dock__space" />
        {at !== undefined && held === 'gate' && (
          <button type="button" className="btn btn--small btn--primary" onClick={() => { setHeld(undefined); setAt(at + 1) }}>
            <Icon name="check" size={14} />{t('pipelines.flow.tryApprove')}
          </button>
        )}
        {stages.length > 1 && (
          <button type="button" className="btn btn--small" onClick={() => { setHeld(undefined); setAt(0) }}>
            <Icon name="boat" size={14} />{t('pipelines.flow.rehearse')}
          </button>
        )}
      </div>
      <p className="route__log" aria-live="polite">{narration()}</p>

      {stages.length > 0 && (
        <div className="route__summary" aria-label={t('pipelines.flow.summary')} role="group">
          <strong>{t('pipelines.flow.summary')}</strong>
          {stages.map((x, i) => <p key={i}>{sentence(x, i)}</p>)}
        </div>
      )}
    </div>
  )
}
