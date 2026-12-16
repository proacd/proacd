import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { Application } from '../types'
import { Icon } from './Icon'
import { useToast } from './Toast'

/** Asks for one sync. `compact` is the icon-only form used on list rows. */
export function SyncButton({ app, compact = false, tile = false }: { app: Application; compact?: boolean; tile?: boolean }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const { namespace, name } = app.metadata
  const sync = useMutation({
    mutationFn: () => api.sync(namespace, name),
    onSuccess: () => {
      toast(t('apps.syncRequested', { name }))
      void qc.invalidateQueries({ queryKey: ['application', namespace, name] })
      void qc.invalidateQueries({ queryKey: ['applications'] })
    },
    onError: (e) => toast(e instanceof Error ? e.message : String(e)),
  })
  const icon = <Icon name="sync" size={compact ? 15 : 16} className={sync.isPending ? 'spin' : undefined} />
  if (tile) {
    return (
      <button className="btn btn--small" disabled={sync.isPending} onClick={() => sync.mutate()}>
        {icon}{t('apps.sync')}
      </button>
    )
  }
  if (compact) {
    return (
      <button
        className="btn btn--small row-action"
        disabled={sync.isPending}
        aria-label={t('apps.syncApp', { name })}
        onClick={(e) => { e.stopPropagation(); sync.mutate() }}
      >
        {icon}{t('apps.sync')}
      </button>
    )
  }
  return (
    <button className="btn btn--primary" disabled={sync.isPending} onClick={() => sync.mutate()}>
      {icon}{t('apps.sync')}
    </button>
  )
}
