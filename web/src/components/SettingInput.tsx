import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useEffect } from 'react'
import type { Param } from '../yamlParams'

/** In a form, Enter in one of these fields must not save the whole form. */
export const onEnter = (run?: () => void) => (e: React.KeyboardEvent) => {
  if (e.key !== 'Enter') return
  e.preventDefault()
  run?.()
}

/**
 * The field of one value, chosen by what the value is: nobody is asked for a type. A number that stops being one,
 * like 1 becoming 500m, is kept as a text.
 */
export function SettingInput({ value, onChange, label }: { value: Param['value']; onChange: (v: Param['value']) => void; label: string }) {
  const { t } = useTranslation()
  const [numeric] = useState(typeof value === 'number')
  const [draft, setDraft] = useState(value === null ? '' : String(value))
  const read = (text: string): Param['value'] => (numeric && text.trim() !== '' && Number.isFinite(Number(text)) ? Number(text) : text)
  // The value may be changed from outside, as when it goes back to the general one.
  useEffect(() => {
    setDraft((old) => (read(old) === value ? old : value === null ? '' : String(value)))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value])

  if (typeof value === 'boolean') {
    return (
      <select aria-label={label} value={String(value)} onChange={(e) => onChange(e.target.value === 'true')}>
        <option value="true">{t('values.yes')}</option>
        <option value="false">{t('values.no')}</option>
      </select>
    )
  }
  return (
    <input aria-label={label} value={draft} inputMode={numeric ? 'decimal' : undefined} autoCapitalize="none" spellCheck={false}
      onKeyDown={onEnter()} onChange={(e) => { setDraft(e.target.value); onChange(read(e.target.value)) }} />
  )
}
