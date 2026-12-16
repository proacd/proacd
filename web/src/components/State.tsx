import { useTranslation } from 'react-i18next'

export function Loading() {
  const { t } = useTranslation()
  return <p className="muted" role="status">{t('common.loading')}</p>
}

export function ErrorBox({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const { t } = useTranslation()
  const message = error instanceof Error ? error.message : String(error)
  return (
    <div className="error" role="alert">
      <p>{t('common.error', { message })}</p>
      {onRetry && <button onClick={onRetry}>{t('common.retry')}</button>}
    </div>
  )
}

export function Empty() {
  const { t } = useTranslation()
  return <p className="muted">{t('common.none')}</p>
}
