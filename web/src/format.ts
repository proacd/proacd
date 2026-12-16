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

/** Drops the kubectl instructions the controller adds to a message: the UI has a button for that. */
export function stageMessage(message?: string): string {
  return (message ?? '').split('. Approve it with:')[0]
}
