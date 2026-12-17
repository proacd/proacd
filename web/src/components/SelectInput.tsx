import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Icon } from './Icon'

export interface SelectOption {
  value: string
  label: string
}

interface Props {
  value: string
  onChange: (next: string) => void
  options: SelectOption[]
  /** What the field is called: read by assistive technology and used by tests; the visible label is outside. */
  label: string
  /** Shown when nothing is picked. A field that always shows its placeholder works as an "add" menu. */
  placeholder?: string
  /** A word typed that is not in the list can be used as it is: "Use x". */
  creatable?: boolean
  disabled?: boolean
  required?: boolean
  /** Opens the list above the field: for fields at the bottom of the screen. */
  up?: boolean
  /** For the dark side rail. */
  rail?: boolean
  /** A small icon at the start of the field. */
  icon?: ReactNode
}

/**
 * The single choice that looks and behaves like the multiple one (ChipsInput): it opens on focus with every
 * option, typing filters it, a click or Enter picks and closes it, and the picked one is checked.
 */
export function SelectInput({ value, onChange, options, label, placeholder, creatable, disabled, required, up, rail, icon }: Props) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState('')
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  const root = useRef<HTMLDivElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const listId = useId()

  // A value that is not in the list (typed before) is shown as it is.
  const selected = options.find((o) => o.value === value) ?? (creatable && value ? { value, label: value } : undefined)
  const query = draft.trim().toLowerCase()
  const shown = query ? options.filter((o) => o.label.toLowerCase().includes(query)) : options
  const typed = draft.trim()
  const canUse = creatable && typed !== '' && !options.some((o) => o.value === typed || o.label.toLowerCase() === query)
  const choices = canUse ? [...shown, { value: typed, label: t('common.useOption', { name: typed }) }] : shown

  useEffect(() => {
    if (!open) return
    const away = (e: MouseEvent) => { if (!root.current?.contains(e.target as Node)) { setOpen(false); setDraft('') } }
    document.addEventListener('mousedown', away)
    return () => document.removeEventListener('mousedown', away)
  }, [open])

  const show = () => {
    if (disabled || open) return
    setOpen(true)
    setActive(Math.max(0, options.findIndex((o) => o.value === value)))
  }
  const close = () => { setOpen(false); setDraft('') }
  const pick = (o: SelectOption) => {
    onChange(o.value)
    close()
    input.current?.focus()
  }
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (!open) return show()
      if (choices.length > 0) setActive((a) => (e.key === 'ArrowDown' ? (a + 1) % choices.length : (a <= 0 ? choices.length : a) - 1))
    } else if (e.key === 'Enter' && open) {
      // Enter in a closed field still submits the form around it.
      const choice = choices[active] ?? (choices.length === 1 ? choices[0] : undefined)
      e.preventDefault()
      if (choice) pick(choice)
    } else if (e.key === 'Escape' && open) {
      e.stopPropagation()
      e.nativeEvent.stopImmediatePropagation()
      close()
    } else if (e.key === 'Tab') {
      close()
    }
  }

  return (
    <div ref={root} className={`selectin${disabled ? ' selectin--off' : ''}${rail ? ' selectin--rail' : ''}${up ? ' selectin--up' : ''}`}>
      <div className="selectin__box" onClick={() => { if (!disabled) { input.current?.focus(); show() } }}>
        {icon && <span className="selectin__icon" aria-hidden="true">{icon}</span>}
        <input
          ref={input} className="selectin__input" aria-label={label} placeholder={selected ? (open ? selected.label : undefined) : placeholder}
          role="combobox" aria-expanded={open} aria-controls={listId} aria-autocomplete="list"
          value={open ? draft : (selected?.label ?? '')} required={required} disabled={disabled} autoComplete="off" spellCheck={false}
          onChange={(e) => { setDraft(e.target.value); setActive(0) }}
          onFocus={show} onKeyDown={onKey}
        />
        <span className="selectin__chevron" aria-hidden="true"><Icon name="chevron" size={14} /></span>
      </div>
      {open && !disabled && (
        <ul id={listId} className="chipsin__list selectin__list" role="listbox" aria-label={label}>
          {choices.length === 0 && <li className="chipsin__empty muted">{t('common.noOptions')}</li>}
          {choices.map((o, i) => {
            const create = canUse && i === choices.length - 1
            const on = !create && o.value === value
            return (
              <li
                key={o.value} role="option" aria-selected={on}
                className={`chipsin__opt${i === active ? ' is-active' : ''}${create ? ' is-create' : ''}`}
                // Keep the focus in the field while the list closes.
                onMouseDown={(e) => e.preventDefault()} onMouseEnter={() => setActive(i)} onClick={() => pick(o)}
              >
                <span className="chipsin__check" aria-hidden="true">{on && <Icon name="check" size={14} strokeWidth={2.4} />}{create && <Icon name="plus" size={14} />}</span>
                {o.label}
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}
