import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { Application } from '../types'
import { Icon } from './Icon'
import { useToast } from './Toast'

/** Stops the automatic sync of an application, or resumes it. `compact` is the icon-only form of list rows. */
export function PauseButton({ app, compact = false }: { app: Application; compact?: boolean }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const { namespace, name } = app.metadata
  const paused = Boolean(app.spec.paused)
  const change = useMutation({
    mutationFn: () => api.pauseApplication(namespace, name, !paused),
    onSuccess: () => {
      toast(t(paused ? 'apps.resumed' : 'apps.pausedToast', { name }))
      void qc.invalidateQueries({ queryKey: ['application', namespace, name] })
      void qc.invalidateQueries({ queryKey: ['applications'] })
    },
    onError: (e) => toast(e instanceof Error ? e.message : String(e), 'bad'),
  })
  const label = t(paused ? 'apps.resume' : 'apps.pause')
  const icon = <Icon name={paused ? 'play' : 'pause'} size={compact ? 15 : 16} />
  return compact ? (
    <button
      className="icon-tab" data-tip={label} aria-label={`${label}: ${name}`} disabled={change.isPending} aria-busy={change.isPending}
      onClick={(e) => { e.stopPropagation(); change.mutate() }}
    >
      {icon}
    </button>
  ) : (
    <button className="btn" disabled={change.isPending} aria-busy={change.isPending} onClick={() => change.mutate()}>{icon}{label}</button>
  )
}

/** Says that an application does not sync by itself. */
export function PausedChip({ app }: { app: Application }) {
  const { t } = useTranslation()
  if (!app.spec.paused) return null
  return <span className="chip chip--warn"><Icon name="pause" size={12} />{t('apps.paused')}</span>
}
