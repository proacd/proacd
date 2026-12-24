/** Shortens a Git revision for display. */
export function shortRevision(rev?: string): string {
  if (!rev) return '–'
  return /^[0-9a-f]{40}$/.test(rev) ? rev.slice(0, 7) : rev
}

/** A tone name for a status, used to pick a color. */
export function tone(status?: string): 'good' | 'warn' | 'bad' | 'muted' {
  switch (status) {
    case 'Synced':
    case 'Healthy':
      return 'good'
    case 'OutOfSync':
    case 'Progressing':
    case 'WaitingApproval':
    case 'Scheduled':
    case 'Approved':
    case 'Promoting':
      return 'warn'
    case 'Degraded':
    case 'Missing':
    case 'Failed':
      return 'bad'
    default:
      return 'muted'
  }
}

export function formatTime(iso: string | undefined, locale: string): string {
  if (!iso) return '–'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? '–' : d.toLocaleString(locale)
}

/** A Go duration such as "72h0m0s" in seconds; 0 when there is none. */
export function durationSeconds(d?: string): number {
  if (!d) return 0
  const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+(?:\.\d+)?)s)?$/.exec(d)
  return m ? Number(m[1] ?? 0) * 3600 + Number(m[2] ?? 0) * 60 + Number(m[3] ?? 0) : 0
}

/** "2d 4h", "5h 10m", "12m": how long until a time, or 0 seconds ago. */
export function until(iso: string | undefined, now = Date.now()): string {
  const t = iso ? new Date(iso).getTime() : NaN
  if (Number.isNaN(t)) return ''
  const mins = Math.max(0, Math.ceil((t - now) / 60000))
  const d = Math.floor(mins / 1440), h = Math.floor((mins % 1440) / 60), m = mins % 60
  if (d > 0) return h > 0 ? `${d}d ${h}h` : `${d}d`
  if (h > 0) return m > 0 ? `${h}h ${m}m` : `${h}h`
  return `${Math.max(m, 1)}m`
}

/** Drops the kubectl instructions the controller adds to a message: the UI has a button for that. */
export function stageMessage(message?: string): string {
  return (message ?? '').split('. Approve it with:')[0]
}

/** "3 minutes ago", in the language of the page. */
export function ago(iso: string | undefined, locale: string, now = Date.now()): string {
  if (!iso) return '–'
  const then = new Date(iso).getTime()
  if (Number.isNaN(then)) return '–'
  const seconds = Math.round((then - now) / 1000)
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: 'auto', style: 'short' })
  const steps: [Intl.RelativeTimeFormatUnit, number][] = [
    ['year', 31_536_000], ['month', 2_592_000], ['day', 86_400], ['hour', 3_600], ['minute', 60],
  ]
  for (const [unit, size] of steps) {
    if (Math.abs(seconds) >= size) return rtf.format(Math.round(seconds / size), unit)
  }
  return rtf.format(seconds, 'second')
}

export interface Counts {
  total: number
  synced: number
  outOfSync: number
  unknown: number
  healthy: number
  progressing: number
  unhealthy: number
}

/** Sums up the sync and health of a list of applications. */
export function countApps(apps: { status?: { syncStatus?: string; healthStatus?: string } }[]): Counts {
  const c: Counts = { total: apps.length, synced: 0, outOfSync: 0, unknown: 0, healthy: 0, progressing: 0, unhealthy: 0 }
  for (const a of apps) {
    const sync = a.status?.syncStatus
    if (sync === 'Synced') c.synced++
    else if (sync === 'OutOfSync') c.outOfSync++
    else c.unknown++
    const health = a.status?.healthStatus
    if (health === 'Healthy') c.healthy++
    else if (health === 'Progressing') c.progressing++
    else if (health === 'Degraded' || health === 'Missing') c.unhealthy++
  }
  return c
}
