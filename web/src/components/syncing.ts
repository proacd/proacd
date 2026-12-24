import { useSyncExternalStore } from 'react'
import type { Application } from '../types'

// The hub only takes note of a sync request: the controller applies it afterwards. This remembers what an
// application looked like when the sync was asked for, so the screen can tell when the result has arrived.
interface Pending {
  since: number
  syncedAt?: string
  ready: string
}

/** A sync that failed before, and fails again the same way, changes nothing: stop waiting after this long. */
const REPEATED_FAILURE_MS = 20_000
const GIVE_UP_MS = 90_000

const pending = new Map<string, Pending>()
const listeners = new Set<() => void>()
const changed = () => listeners.forEach((l) => l())
const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => void listeners.delete(l)
}

const key = (a: Application) => `${a.metadata.namespace}/${a.metadata.name}`
const readyOf = (a: Application) => a.status?.conditions?.find((c) => c.type === 'Ready')
const signature = (a: Application) => JSON.stringify(readyOf(a) ?? null)

export function startSync(a: Application) {
  pending.set(key(a), { since: Date.now(), syncedAt: a.status?.lastSyncedAt, ready: signature(a) })
  changed()
}

export function endSync(a: Application) {
  if (pending.delete(key(a))) changed()
}

/** Whether the result of the sync that was asked for is in the application. */
export function syncFinished(a: Application, p: Pending, now = Date.now()): boolean {
  if (a.status?.lastSyncedAt !== p.syncedAt) return true
  const failed = readyOf(a)?.status === 'False'
  if (failed && (signature(a) !== p.ready || now - p.since > REPEATED_FAILURE_MS)) return true
  return now - p.since > GIVE_UP_MS
}

export function usePendingSync(a: Application): Pending | undefined {
  return useSyncExternalStore(subscribe, () => pending.get(key(a)))
}
