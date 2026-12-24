import { useTranslation } from 'react-i18next'
import { tone } from '../format'

/** A status as a dot and a word. The dot moves while something is under way. */
export function Badge({ status }: { status?: string }) {
  const { t } = useTranslation()
  const label = status ? t(`status.${status}`, { defaultValue: status }) : '–'
  const t1 = tone(status)
  const moving = status === 'Progressing' || status === 'Promoting' || status === 'Approved'
  return (
    <span className={`chip chip--${t1}`}>
      <span className={moving ? 'chip__dot chip__dot--moving' : 'chip__dot'} aria-hidden="true" />
      <span>{label}</span>
    </span>
  )
}
