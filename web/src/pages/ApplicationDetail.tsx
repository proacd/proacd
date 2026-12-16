import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link, useParams } from 'react-router-dom'
import { api, ApiError } from '../api'
import { Badge } from '../components/Badge'
import { ErrorBox, Loading } from '../components/State'
import { formatTime, shortRevision } from '../format'

export function ApplicationDetail() {
  const { t, i18n } = useTranslation()
  const { namespace = '', name = '' } = useParams()
  const qc = useQueryClient()
  const q = useQuery({
    queryKey: ['application', namespace, name],
    queryFn: () => api.application(namespace, name),
    refetchInterval: 5_000,
    retry: (count, err) => !(err instanceof ApiError && err.status === 404) && count < 2,
  })
  const sync = useMutation({
    mutationFn: () => api.sync(namespace, name),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ['application', namespace, name] }),
  })

  if (q.isLoading) return <Loading />
  if (q.error instanceof ApiError && q.error.status === 404) return <p>{t('apps.notFound')}</p>
  if (q.isError) return <ErrorBox error={q.error} onRetry={() => void q.refetch()} />
  const a = q.data
  if (!a) return null
  const s = a.status ?? {}

  return (
    <section>
      <p><Link to="/applications">← {t('common.back')}</Link></p>
      <div className="page-head">
        <h1>{a.metadata.name}</h1>
        <button className="primary" disabled={sync.isPending} onClick={() => sync.mutate()}>
          {t('apps.sync')}
        </button>
      </div>
      {sync.isSuccess && <p className="notice" role="status">{t('apps.syncRequested')}</p>}
      {sync.isError && <ErrorBox error={sync.error} />}

      <dl className="facts">
        <div><dt>{t('apps.syncStatus')}</dt><dd><Badge status={s.syncStatus ?? 'Unknown'} /></dd></div>
        <div><dt>{t('apps.health')}</dt><dd><Badge status={s.healthStatus ?? 'Unknown'} /></dd></div>
        <div><dt>{t('common.project')}</dt><dd>{a.spec.project}</dd></div>
        <div>
          <dt>{t('apps.source')}</dt>
          <dd>{a.spec.source.repository}{a.spec.source.path ? ` / ${a.spec.source.path}` : ''} @ {a.spec.source.targetRevision ?? 'HEAD'}</dd>
        </div>
        <div>
          <dt>{t('apps.destination')}</dt>
          <dd>{a.spec.destination.cluster} / {a.spec.destination.namespace ?? '–'}</dd>
        </div>
        <div><dt>{t('common.revision')}</dt><dd><code>{shortRevision(s.revision)}</code></dd></div>
        <div><dt>{t('apps.lastSynced')}</dt><dd>{formatTime(s.lastSyncedAt, i18n.language)}</dd></div>
      </dl>

      {s.outOfSyncReason && (
        <>
          <h2>{t('apps.outOfSync')}</h2>
          <pre className="reason">{s.outOfSyncReason}</pre>
        </>
      )}
      {(s.conditions ?? []).filter((c) => c.status !== 'True').map((c) => (
        <p key={c.type} className="error" role="alert">{c.message ?? c.reason}</p>
      ))}

      {(s.resources ?? []).length > 0 && (
        <>
          <h2>{t('apps.resources')}</h2>
          <table>
            <thead>
              <tr><th>{t('common.kind')}</th><th>{t('common.namespace')}</th><th>{t('common.name')}</th></tr>
            </thead>
            <tbody>
              {(s.resources ?? []).map((r) => (
                <tr key={`${r.group}/${r.kind}/${r.namespace}/${r.name}`}>
                  <td>{r.kind}</td><td>{r.namespace ?? '–'}</td><td>{r.name}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
    </section>
  )
}
