import type { Application, Pipeline } from './types'

/**
 * What a person calls an application: the same thing running in one or more environments. The hub keeps one
 * Application for each environment.
 */
export interface Unit {
  key: string
  name: string
  project: string
  /** One per environment, in the order of the promotion. */
  apps: Application[]
  /** The promotion between those environments, when there is one. */
  pipeline?: Pipeline
}

/** Where an environment usually comes in a promotion. */
export const environmentRank = (environment: string) => {
  const found = ['dev', 'test', 'qa', 'stg', 'staging', 'hom', 'prod'].findIndex((n) => environment.includes(n))
  return found < 0 ? 5 : found
}

/** An environment without the name of the project it starts with: "shop-prod" of shop is "prod". */
export const environmentLabel = (a: Application) => {
  const name = a.spec.environment ?? a.metadata.name
  return name.startsWith(`${a.spec.project}-`) ? name.slice(a.spec.project.length + 1) : name
}

/** An image as its short name and the version of it that runs: the tag, or the start of the digest. */
export function imageVersion(image: string): { name: string; version: string } {
  const [ref, digest] = image.split('@')
  const last = ref.slice(ref.lastIndexOf('/') + 1)
  const colon = last.indexOf(':')
  const name = colon < 0 ? last : last.slice(0, colon)
  return { name, version: colon >= 0 ? last.slice(colon + 1) : digest ? digest.slice(0, 'sha256:'.length + 7) : 'latest' }
}

/**
 * Colours that only tell environments apart, whatever they are called and however many there are: they are given in
 * order and start again after the last. No red, amber or green, which would read as the state of the environment.
 * White text reads on all of them.
 */
export const environmentColors = ['#0b6e8e', '#6d4fc4', '#3d55b8', '#96408c', '#51687a', '#7a5a48']

export const environmentColor = (position: number) => environmentColors[position % environmentColors.length]

/**
 * An approval is recorded on the pipeline before the hub acts on it. Until then the stage still says it waits for
 * one; here it says it was given, so nobody is asked twice.
 */
export function withApprovals(p: Pipeline): Pipeline {
  if (!p.status?.stages) return p
  const stages = p.status.stages.map((s) =>
    s.phase === 'WaitingApproval' && s.proposal && p.metadata.annotations?.[`approve.gitops.proacd.io/${s.name}`] === s.proposal
      ? { ...s, phase: 'Approved', message: undefined }
      : s)
  return { ...p, status: { ...p.status, stages } }
}

/** The versions of the images an application runs, as one short text. */
export const runningVersion = (a: Application) =>
  [...new Set((a.status?.images ?? []).map((i) => imageVersion(i).version))].join(', ') || '–'

/**
 * What is going on with an application right now: it was just created and nothing is known yet, or a change is on
 * its way to the cluster. A failure is not activity: it waits for a person.
 */
export function activity(a: Application): 'loading' | 'syncing' | undefined {
  const s = a.status
  if ((s?.conditions ?? []).some((c) => c.status !== 'True')) return undefined
  if (s?.healthStatus === 'Progressing') return 'syncing'
  if (!s?.syncStatus) return 'loading'
  const automated = Boolean(a.spec.syncPolicy?.automated) && !a.spec.paused
  if (automated && s.syncStatus === 'OutOfSync' && s.sourceRevision && s.revision !== s.sourceRevision) return 'syncing'
  return undefined
}

/** What an environment runs: for a managed application, the commit of the templates of its version. */
export const runningCommit = (a: Application) => (a.spec.source.values ? a.status?.templatesRevision : a.status?.revision)

export const appKey = (a: Application) => `${a.metadata.namespace}/${a.metadata.name}`

const inPath = (path: string | undefined, folder: string | undefined) =>
  Boolean(path && folder && (path === folder || path.startsWith(`${folder}/`)))

/**
 * Puts together the applications that are one and the same: those of a folder of the configuration repository, which
 * are the ones ProaCD manages and promotes. Everything else stays on its own.
 */
export function buildUnits(apps: Application[], pipelines: Pipeline[], configRepository?: string): Unit[] {
  const units: Unit[] = []
  const taken = new Set<string>()
  const add = (unit: Unit) => {
    unit.apps.forEach((a) => taken.add(appKey(a)))
    units.push(unit)
  }

  const managed = new Map<string, Application[]>()
  for (const a of apps) {
    const values = a.spec.source.values
    const folder = /^projects\/([^/]+)\/apps\/([^/]+)$/.exec(values?.path ?? '')
    if (!configRepository || values?.repository !== configRepository || folder?.[1] !== a.spec.project) continue
    const key = `${a.spec.project}/${folder[2]}`
    managed.set(key, [...(managed.get(key) ?? []), a])
  }
  for (const [key, members] of managed) {
    const environment = (a: Application) => a.spec.environment ?? a.metadata.name
    const pipeline = pipelines.find((p) => p.spec.project === members[0].spec.project && p.spec.repository === configRepository &&
      p.spec.stages.some((s) => inPath(s.path, members[0].spec.source.values?.path)))
    const stage = (a: Application) => pipeline?.spec.stages.findIndex((s) => s.environment === a.spec.environment) ?? -1
    const order = (a: Application) => (stage(a) >= 0 ? stage(a) : 100 + environmentRank(environment(a)))
    add({ key, name: key.slice(key.indexOf('/') + 1), project: members[0].spec.project, pipeline,
      apps: [...members].sort((x, y) => order(x) - order(y) || environment(x).localeCompare(environment(y))) })
  }

  for (const a of apps) {
    if (!taken.has(appKey(a))) units.push({ key: appKey(a), name: a.metadata.name, project: a.spec.project, apps: [a] })
  }
  return units
}
