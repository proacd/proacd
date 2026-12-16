import { useTranslation } from 'react-i18next'
import { tone } from '../format'

/** A colored label for a sync, health or promotion status. */
export function Badge({ status }: { status?: string }) {
  const { t } = useTranslation()
  const label = status ? t(`status.${status}`, { defaultValue: status }) : '–'
  return <span className={`badge badge-${tone(status)}`}>{label}</span>
}
