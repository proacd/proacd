import { useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import type { Application } from '../types'
import { activity } from '../units'

/** Turns while something is on its way to the cluster, and looks again more often until it arrives. */
export function ActivityChip({ app }: { app: Application }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const doing = activity(app)
  const { namespace, name } = app.metadata
  useEffect(() => {
    if (!doing) return
    const timer = setInterval(() => {
      void qc.invalidateQueries({ queryKey: ['application', namespace, name] })
      void qc.invalidateQueries({ queryKey: ['applications'] })
    }, 2_000)
    return () => clearInterval(timer)
  }, [doing, qc, namespace, name])
  if (!doing) return null
  return <span className="chip activity" role="status">{t(doing === 'loading' ? 'apps.loadingApp' : 'apps.syncing')}</span>
}
