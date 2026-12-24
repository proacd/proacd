import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { Application } from '../types'
import { Icon } from './Icon'
import { endSync, startSync, syncFinished, usePendingSync } from './syncing'
import { useToast } from './Toast'

/** Asks for one sync and shows it until the result arrives. `compact` is the icon-only form used on list rows. */
export function SyncButton({ app, compact = false, tile = false, environment }: {
  app: Application
  compact?: boolean
  tile?: boolean
  /** Named on the button when the page is about one of several environments. */
  environment?: string
}) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const { namespace, name } = app.metadata
  const sync = useMutation({
    mutationFn: () => api.sync(namespace, name),
    onMutate: () => startSync(app),
    onSuccess: () => {
      toast(t('apps.syncRequested', { name }))
      void qc.invalidateQueries({ queryKey: ['application', namespace, name] })
      void qc.invalidateQueries({ queryKey: ['applications'] })
    },
    onError: (e) => {
      endSync(app)
      toast(e instanceof Error ? e.message : String(e), 'bad')
    },
  })
  const pending = usePendingSync(app)
  const busy = sync.isPending || Boolean(pending)

  useEffect(() => {
    if (pending && !sync.isPending && syncFinished(app, pending)) {
      endSync(app)
      void qc.invalidateQueries({ queryKey: ['tree', namespace, name] })
    }
  })
  // Look more often while waiting.
  useEffect(() => {
    if (!pending) return
    const timer = setInterval(() => {
      void qc.invalidateQueries({ queryKey: ['application', namespace, name] })
      void qc.invalidateQueries({ queryKey: ['applications'] })
    }, 1_500)
    return () => clearInterval(timer)
  }, [pending, qc, namespace, name])

  const icon = <Icon name="sync" size={compact ? 15 : 16} className={busy ? 'spin' : undefined} />
  const label = busy ? t('apps.syncing') : environment ? t('apps.syncEnv', { environment }) : t('apps.sync')
  if (tile) {
    return (
      <button className="btn btn--small" disabled={busy} aria-busy={busy} onClick={() => sync.mutate()}>
        {icon}{label}
      </button>
    )
  }
  if (compact) {
    return (
      <button
        className="btn btn--small row-action"
        disabled={busy} aria-busy={busy}
        aria-label={t('apps.syncApp', { name })}
        onClick={(e) => { e.stopPropagation(); sync.mutate() }}
      >
        {icon}{label}
      </button>
    )
  }
  return (
    <button className="btn btn--primary" disabled={busy} aria-busy={busy} onClick={() => sync.mutate()}>
      {icon}{label}
    </button>
  )
}
