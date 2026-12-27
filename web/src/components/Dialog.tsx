import { useEffect, useId, useRef, type FormEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ErrorBox } from './State'
import { useToast } from './Toast'

/** The dialogs that are open, the one in front last: a dialog may open another, and Esc closes only that one. */
const open: symbol[] = []

interface Props {
  title: string
  onClose: () => void
  children: ReactNode
  /** Makes the dialog a form: Enter submits. Without it, only `actions` are shown. */
  onSubmit?: () => void
  submitLabel?: string
  /** The submit button warns instead of inviting: for things that cannot be undone. */
  danger?: boolean
  busy?: boolean
  error?: unknown
  wide?: boolean
  /** Extra buttons on the left of the footer. */
  extra?: ReactNode
}

/** A modal dialog. Esc and a click outside close it; the first field gets the focus (a select would open its list, so it is skipped). */
export function Dialog({ title, onClose, children, onSubmit, submitLabel, danger, busy, error, wide, extra }: Props) {
  const { t } = useTranslation()
  const box = useRef<HTMLDivElement>(null)
  const down = useRef(false)
  const toast = useToast()
  const titleId = useId()

  // The error also shows as a notice: in a long form it may be out of sight.
  useEffect(() => {
    if (error != null) toast(error instanceof Error ? error.message : String(error), 'bad')
  }, [error, toast])

  useEffect(() => {
    const self = Symbol()
    open.push(self)
    const before = document.activeElement as HTMLElement | null
    const first = box.current?.querySelector<HTMLElement>('input:not([type=hidden]):not(:disabled):not([role=combobox]), select, textarea, button.btn')
    first?.focus()
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && open[open.length - 1] === self && onClose()
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('keydown', onKey)
      open.splice(open.indexOf(self), 1)
      // Back to where the person was, such as the button that opened this dialog.
      before?.focus()
    }
    // The first field is focused once, when the dialog opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!busy) onSubmit?.()
  }

  const body = (
    <>
      <h2 className="dialog__title" id={titleId}>{title}</h2>
      {children}
      {error != null && <ErrorBox error={error} />}
      <div className="dialog__actions">
        {extra && <div className="dialog__extra">{extra}</div>}
        <button type="button" className="btn" onClick={onClose}>{onSubmit ? t('common.cancel') : t('common.close')}</button>
        {onSubmit && (
          <button type="submit" className={`btn ${danger ? 'btn--warn' : 'btn--primary'}`} disabled={busy} aria-busy={busy}>
            {submitLabel ?? t('common.save')}
          </button>
        )}
      </div>
    </>
  )

  return (
    <div
      className="overlay"
      // Only a click that starts and ends outside closes it: selecting text in a field must not.
      onMouseDown={(e) => { down.current = e.target === e.currentTarget }}
      onClick={(e) => { if (down.current && e.target === e.currentTarget) onClose() }}
    >
      <div ref={box} className={`dialog${wide ? ' dialog--wide' : ''}`} role="dialog" aria-modal="true" aria-labelledby={titleId}>
        {onSubmit ? <form className="dialog__form" onSubmit={submit}>{body}</form> : body}
      </div>
    </div>
  )
}
