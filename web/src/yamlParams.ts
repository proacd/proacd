import { isMap, isScalar, parseDocument, type Document } from 'yaml'

/** One value of a YAML document, by where it is: ["resources", "limits", "cpu"] or ["hosts", 0]. */
export interface Param {
  path: (string | number)[]
  value: string | number | boolean | null
  /** A list or an object with nothing in it: there is no value to type. */
  empty?: '[]' | '{}'
}

export type Kind = 'text' | 'number' | 'boolean'

export const kindOf = (value: Param['value']): Kind => (typeof value === 'number' ? 'number' : typeof value === 'boolean' ? 'boolean' : 'text')

/** How a path is written: resources.limits.cpu, hosts[0].name */
export const paramName = (path: Param['path']) =>
  path.reduce<string>((name, key) => (typeof key === 'number' ? `${name}[${key}]` : name ? `${name}.${key}` : key), '')

/** A typed name as a path: dots go down a level and [0] picks an item of a list. */
export const paramPath = (name: string): Param['path'] =>
  name.split('.').flatMap((part) => {
    const at = /^([^[\]]*)((?:\[\d+\])*)$/.exec(part.trim())
    if (!at) return [part.trim()]
    return [...(at[1] ? [at[1]] : []), ...[...at[2].matchAll(/\d+/g)].map((n) => Number(n[0]))]
  })

/** The document of a text, or nothing when it is not a YAML object that can be shown as parameters. */
function read(text: string): Document | null {
  const doc = parseDocument(text)
  if (doc.errors.length > 0 || (doc.contents !== null && !isMap(doc.contents))) return null
  return doc
}

/** Why a text is not valid YAML, or nothing. */
export const yamlError = (text: string): string => parseDocument(text).errors[0]?.message.split('\n')[0] ?? ''

/** The parameters of a text, or nothing when only the YAML editor can show it. */
export function toParams(text: string): Param[] | null {
  const doc = read(text)
  if (!doc) return null
  const out: Param[] = []
  const walk = (value: unknown, path: Param['path']) => {
    const entries: [string | number, unknown][] | null = Array.isArray(value)
      ? value.map((v, i) => [i, v])
      : value !== null && typeof value === 'object' && !(value instanceof Date) ? Object.entries(value) : null
    if (!entries) out.push({ path, value: value instanceof Date ? value.toISOString() : (value as Param['value']) })
    else if (entries.length === 0) out.push({ path, value: null, empty: Array.isArray(value) ? '[]' : '{}' })
    else entries.forEach(([k, v]) => walk(v, [...path, k]))
  }
  try {
    const root: unknown = doc.toJS()
    if (root && Object.keys(root).length > 0) walk(root, [])
  } catch {
    return null
  }
  return out
}

const write = (doc: Document) => (isMap(doc.contents) && doc.contents.items.length === 0 ? '' : doc.toString({ lineWidth: 0 }))

/**
 * The text with one value changed, keeping comments and the order of everything else. It fails when the path goes
 * through something that is not an object or a list.
 */
export function setParam(text: string, path: Param['path'], value: Param['value']): string {
  const doc = read(text)
  if (!doc || path.length === 0) throw new Error('not a YAML object')
  if (doc.contents === null) doc.contents = doc.createNode({}) as never
  const node = doc.getIn(path, true)
  // The same node keeps its comment and its quotes.
  if (isScalar(node)) node.value = value
  else doc.setIn(path, value)
  return write(doc)
}

/** The text without one value, and without the objects that are left empty by it. */
export function removeParam(text: string, path: Param['path']): string {
  const doc = read(text)
  if (!doc) throw new Error('not a YAML object')
  doc.deleteIn(path)
  for (let i = path.length - 1; i > 0; i--) {
    const parent = doc.getIn(path.slice(0, i), true) as { items?: unknown[] } | undefined
    if (parent?.items?.length !== 0) break
    doc.deleteIn(path.slice(0, i))
  }
  return write(doc)
}
