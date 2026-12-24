import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { ago, formatTime, shortRevision } from '../format'
import type { Application, SyncRecord } from '../types'
import { Dialog } from './Dialog'
import { Icon } from './Icon'
import { useToast } from './Toast'

/** The last syncs of an application, newest first, each of which can be gone back to. */
export function HistoryPanel({ app, canRollback }: { app: Application; canRollback: boolean }) {
  const { t, i18n } = useTranslation()
  const [asking, setAsking] = useState<SyncRecord>()
  const history = [...(app.status?.history ?? [])].reverse()
  if (history.length === 0) return null
  // The newest sync of the revision the application is at is the current one.
  const current = history.find((h) => h.revision === app.status?.revision)?.id

  return (
    <section className="panel" aria-labelledby="history-title">
      <div className="panel__head">
        <h2 className="panel__title" id="history-title">{t('history.title')}</h2>
        <span className="muted mono">{history.length}</span>
      </div>
      <div className="list history">
        <table>
          <thead>
            <tr>
              <th>{t('history.revision')}</th><th>{t('history.when')}</th><th>{t('history.trigger')}</th><th>{t('history.by')}</th><th />
            </tr>
          </thead>
          <tbody>
            {history.map((h) => (
              <tr key={h.id}>
                <td><span className="pennant">{shortRevision(h.revision)}</span> {h.id === current && <span className="chip">{t('history.current')}</span>}</td>
                <td title={formatTime(h.syncedAt, i18n.language)}>{ago(h.syncedAt, i18n.language)}</td>
                <td>{t(`history.triggers.${h.trigger}`, { defaultValue: h.trigger })}</td>
                <td>{h.by ?? '–'}</td>
                <td className="history__action">
                  {canRollback && h.revision !== app.status?.revision && !app.spec.source.builtin && (
                    <button className="btn btn--small" onClick={() => setAsking(h)} aria-label={t('history.rollbackTo', { revision: shortRevision(h.revision) })}>
                      <Icon name="undo" size={14} />{t('history.rollback')}
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {asking && <RollbackDialog app={app} to={asking} onClose={() => setAsking(undefined)} />}
    </section>
  )
}

function RollbackDialog({ app, to, onClose }: { app: Application; to: SyncRecord; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const { namespace, name } = app.metadata
  const automated = Boolean(app.spec.syncPolicy?.automated) && !app.spec.paused
  const [pause, setPause] = useState(false)
  const run = useMutation({
    mutationFn: () => api.rollback(namespace, name, { id: to.id, pauseAutoSync: pause }),
    onSuccess: () => {
      toast(t('history.requested', { name, revision: shortRevision(to.revision) }))
      void qc.invalidateQueries({ queryKey: ['application', namespace, name] })
      void qc.invalidateQueries({ queryKey: ['applications'] })
      onClose()
    },
  })
  return (
    <Dialog
      title={t('history.rollbackTitle', { name })} onClose={onClose} onSubmit={() => run.mutate()}
      submitLabel={t('history.rollback')} danger busy={run.isPending} error={run.error}
    >
      <p>{t('history.rollbackText', { from: shortRevision(app.status?.revision), to: shortRevision(to.revision) })}</p>
      <p className="muted">{t('history.rollbackNote')}</p>
      {automated && (
        <label className="check">
          <input type="checkbox" checked={pause} onChange={(e) => setPause(e.target.checked)} />
          <span>{t('history.pause')}<small className="muted"> {t('history.pauseHint')}</small></span>
        </label>
      )}
    </Dialog>
  )
}
