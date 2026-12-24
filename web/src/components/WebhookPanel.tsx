import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { RepositoryRef, WebhookInfo } from '../types'
import { useToast } from './Toast'

/** Lets the Git host tell the hub about a push, so applications look at Git at once instead of at their next check. */
export function WebhookPanel({ repository }: { repository: RepositoryRef }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  // The secret is shown once, right after it is made: the hub keeps it and never sends it back.
  const [made, setMade] = useState<WebhookInfo>()
  const refresh = () => qc.invalidateQueries({ queryKey: ['repositories'] })
  const make = useMutation({
    mutationFn: () => api.createWebhook(repository.namespace, repository.name),
    onSuccess: (info) => { setMade(info); void refresh() },
    onError: (e: Error) => toast(e.message),
  })
  const drop = useMutation({
    mutationFn: () => api.deleteWebhook(repository.namespace, repository.name),
    onSuccess: () => { setMade(undefined); void refresh(); toast(t('webhook.removed')) },
    onError: (e: Error) => toast(e.message),
  })
  const has = repository.webhook || made !== undefined

  return (
    <fieldset className="field field--group">
      <legend>{t('webhook.title')}</legend>
      <small className="muted">{has ? t('webhook.on') : t('webhook.off')}</small>
      {made && (
        <div className="webhook">
          <label className="field">
            <span>{t('webhook.url')}</span>
            <input readOnly value={`${window.location.origin}${made.path}`} onFocus={(e) => e.currentTarget.select()} />
          </label>
          <label className="field">
            <span>{t('webhook.secret')}</span>
            <input readOnly value={made.secret} onFocus={(e) => e.currentTarget.select()} />
            <small className="muted">{t('webhook.once')}</small>
          </label>
          <small className="muted">{t('webhook.howto')}</small>
        </div>
      )}
      <div className="row">
        <button type="button" className="btn btn--small" disabled={make.isPending} aria-busy={make.isPending} onClick={() => make.mutate()}>
          {has ? t('webhook.renew') : t('webhook.create')}
        </button>
        {has && (
          <button type="button" className="btn btn--small" disabled={drop.isPending} aria-busy={drop.isPending} onClick={() => drop.mutate()}>{t('webhook.remove')}</button>
        )}
      </div>
    </fieldset>
  )
}
