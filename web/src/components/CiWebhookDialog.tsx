import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { ciSnippets } from '../ciSnippets'
import { formatTime } from '../format'
import type { Pipeline } from '../types'
import { Dialog } from './Dialog'
import { useToast } from './Toast'

/** The address a CI announces new versions to, its token and how to use both in the usual CIs. */
export function CiWebhookDialog({ pipeline, onClose }: { pipeline: Pipeline; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const { namespace, name } = pipeline.metadata
  const key = ['deploy-webhook', namespace, name]
  const hook = useQuery({ queryKey: key, queryFn: () => api.deployWebhook(namespace, name), refetchInterval: false })
  // The token is shown once, right after it is made: the hub keeps only what identifies it.
  const [token, setToken] = useState('')
  const [ci, setCi] = useState('github')

  const make = useMutation({
    mutationFn: () => api.createDeployWebhook(namespace, name),
    onSuccess: (made) => { setToken(made.token ?? ''); void qc.invalidateQueries({ queryKey: key }) },
  })
  const drop = useMutation({
    mutationFn: () => api.deleteDeployWebhook(namespace, name),
    onSuccess: () => { setToken(''); toast(t('ci.removed')); void qc.invalidateQueries({ queryKey: key }) },
  })
  const copy = (text: string) => void navigator.clipboard.writeText(text).then(() => toast(t('ci.copied')))

  const enabled = Boolean(token) || Boolean(hook.data?.enabled)
  const url = hook.data ? `${window.location.origin}${hook.data.path}` : ''
  const snippets = ciSnippets(url)
  const snippet = snippets.find((s) => s.id === ci) ?? snippets[0]
  const error = hook.error ?? make.error ?? drop.error

  return (
    <Dialog wide title={t('ci.title')} onClose={onClose} error={error}>
      <p className="muted">{t('ci.intro', { environment: hook.data?.environment ?? '…' })}</p>
      {enabled && (
        <>
          <label className="field">
            <span>{t('ci.url')}</span>
            <input readOnly value={url} onFocus={(e) => e.currentTarget.select()} />
          </label>
          {token && (
            <label className="field">
              <span>{t('ci.token')}</span>
              <input readOnly value={token} onFocus={(e) => e.currentTarget.select()} />
              <small className="muted">{t('ci.once')}</small>
            </label>
          )}
          {hook.data?.last && <p className="muted">{t('ci.last', { tag: hook.data.last.tag, when: formatTime(hook.data.last.at, i18n.language) })}</p>}
          <div className="tabs" role="group" aria-label={t('ci.how')}>
            {snippets.map((s) => (
              <button key={s.id} type="button" className="tab" aria-pressed={s.id === snippet.id} onClick={() => setCi(s.id)}>{s.label}</button>
            ))}
          </div>
          <p className="muted">{t(`ci.secret.${snippet.id}`)} <span className="mono">{snippet.file}</span></p>
          <pre className="diff" aria-label={snippet.label}>{snippet.code}</pre>
          <div><button type="button" className="btn btn--small" onClick={() => copy(snippet.code)}>{t('ci.copy')}</button></div>
        </>
      )}
      <div className="row">
        <button type="button" className="btn btn--small btn--primary" disabled={!hook.data || make.isPending} aria-busy={make.isPending} onClick={() => make.mutate()}>
          {enabled ? t('ci.renew') : t('ci.create')}
        </button>
        {enabled && (
          <button type="button" className="btn btn--small" disabled={drop.isPending} aria-busy={drop.isPending} onClick={() => drop.mutate()}>{t('ci.remove')}</button>
        )}
      </div>
    </Dialog>
  )
}
