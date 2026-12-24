import type { ServiceValues } from './types'
import { paramName, paramPath, removeParam, setParam, toParams, type Param } from './yamlParams'

/** One setting of an environment, from what all environments share and from what is only its own. */
export interface Setting {
  name: string
  path: Param['path']
  value: Param['value']
  /** The general value, when there is one. */
  common?: Param['value']
  /** The value that only this environment has, when there is one. */
  own?: Param['value']
}

export type Scope = 'own' | 'all'

export const scopeOf = (s: Setting): Scope => (s.own !== undefined ? 'own' : 'all')

/** A list is replaced as a whole, never item by item, so its items stay where they are written. */
export const inList = (s: Setting) => s.path.some((k) => typeof k === 'number')

export function settingsOf(values: ServiceValues): Setting[] {
  const out = new Map<string, Setting>()
  for (const [text, key] of [[values.common, 'common'], [values.environment, 'own']] as const) {
    for (const p of toParams(text) ?? []) {
      if (p.empty) continue
      const name = paramName(p.path)
      const found = out.get(name) ?? { name, path: p.path, value: p.value }
      out.set(name, { ...found, value: p.value, [key]: p.value })
    }
  }
  return [...out.values()]
}

/**
 * Changes what a setting is worth here. A general value is not touched: this environment gets its own, so that a
 * change never reaches the others by accident.
 */
export function change(values: ServiceValues, s: Setting, value: Param['value']): ServiceValues {
  if (inList(s) && s.own === undefined) return { ...values, common: setParam(values.common, s.path, value) }
  return { ...values, environment: setParam(values.environment, s.path, value) }
}

/** Makes a setting count for every environment, or only for this one. */
export function setScope(values: ServiceValues, s: Setting, scope: Scope): ServiceValues {
  if (scope === 'own') return { ...values, environment: setParam(values.environment, s.path, s.value) }
  return { ...values, common: setParam(values.common, s.path, s.value), environment: removeParam(values.environment, s.path) }
}

/** Gives up the value of this environment, going back to the general one; without one of its own, removes it for all. */
export function remove(values: ServiceValues, s: Setting): ServiceValues {
  if (s.own !== undefined) return { ...values, environment: removeParam(values.environment, s.path) }
  return { ...values, common: removeParam(values.common, s.path) }
}

export function add(values: ServiceValues, name: string, value: Param['value'], scope: Scope): ServiceValues {
  const key = scope === 'own' ? 'environment' : 'common'
  return { ...values, [key]: setParam(values[key], paramPath(name), value) }
}

export interface Difference {
  name: string
  before?: Param['value']
  after?: Param['value']
  /** It changes what the other environments run too. */
  everywhere: boolean
}

/** What saving would change, setting by setting. */
export function differences(before: ServiceValues, after: ServiceValues): Difference[] {
  const flat = (v: ServiceValues) => ({
    here: new Map(settingsOf(v).map((s) => [s.name, s])),
    release: new Map((toParams(v.release) ?? []).map((p) => [paramName(p.path), p.value])),
  })
  const a = flat(before)
  const b = flat(after)
  const out: Difference[] = []
  for (const name of new Set([...a.here.keys(), ...b.here.keys()])) {
    const x = a.here.get(name)
    const y = b.here.get(name)
    const everywhere = x?.common !== y?.common
    if (x?.value !== y?.value || x?.own !== y?.own || everywhere) out.push({ name, before: x?.value, after: y?.value, everywhere })
  }
  for (const name of new Set([...a.release.keys(), ...b.release.keys()])) {
    if (a.release.get(name) !== b.release.get(name)) out.push({ name, before: a.release.get(name), after: b.release.get(name), everywhere: false })
  }
  return out
}

/** A name for people: resources.limits.cpu is "Resources › Limits › Cpu". */
export const humanName = (name: string) => name.split('.').map((part) => part.charAt(0).toUpperCase() + part.slice(1)).join(' › ')
