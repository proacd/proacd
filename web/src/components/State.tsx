import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

export function Loading() {
  const { t } = useTranslation()
  return (
    <div className="loading" role="status">
      <span className="loading__bar" aria-hidden="true" />
      <span className="muted">{t('common.loading')}</span>
    </div>
  )
}

export function ErrorBox({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const { t } = useTranslation()
  const message = error instanceof Error ? error.message : String(error)
  return (
    <div className="alert alert--bad" role="alert">
      <p>{t('common.error', { message })}</p>
      {onRetry && (
        <button className="btn btn--small" onClick={onRetry}>
          {t('common.retry')}
        </button>
      )}
    </div>
  )
}

/** A compass rose, for the places where there is nothing to show yet. */
function Compass() {
  return (
    <svg className="empty__art" width="72" height="72" viewBox="0 0 72 72" fill="none" aria-hidden="true">
      <circle cx="36" cy="36" r="30" stroke="currentColor" strokeWidth="1.5" />
      <circle cx="36" cy="36" r="22" stroke="currentColor" strokeWidth="1" strokeDasharray="2 4" />
      <path d="M36 10v8M36 54v8M10 36h8M54 36h8" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
      <path d="m44 28-5.5 10.5L28 44l5.5-10.5L44 28Z" fill="var(--beacon)" />
    </svg>
  )
}

export function Empty({ title, children }: { title?: string; children?: ReactNode }) {
  const { t } = useTranslation()
  return (
    <div className="empty">
      <Compass />
      <p className="empty__title">{title ?? t('common.none')}</p>
      {children && <p className="muted">{children}</p>}
    </div>
  )
}
