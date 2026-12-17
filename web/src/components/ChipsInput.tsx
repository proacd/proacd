import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Icon } from './Icon'

interface Props {
  value: string[]
  onChange: (next: string[]) => void
  label: string
  placeholder?: string
  /** What can be picked from the list. Anything else the user types can still be added, unless `creatable` is false. */
  suggestions?: string[]
  creatable?: boolean
  /** What to show for some values instead of the value itself, such as "All (*)" for "*". */
  labels?: Record<string, string>
  disabled?: boolean
}

/**
 * A multi-select with a list: it opens on focus with every option, typing filters it, a click or Enter
 * picks (and a second one un-picks) without closing it, and a word that is not in the list can be created.
 */
export function ChipsInput({ value, onChange, label, placeholder, suggestions = [], creatable = true, labels = {}, disabled }: Props) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState('')
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  const root = useRef<HTMLDivElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const listId = useId()

  const query = draft.trim()
  // Picked ones stay in the list (checked) so that they can be un-picked there too.
  const options = useMemo(() => {
    const all = [...new Set([...suggestions, ...value])].sort((a, b) => a.localeCompare(b))
    const shown = query ? all.filter((o) => `${o} ${labels[o] ?? ''}`.toLowerCase().includes(query.toLowerCase())) : all
    const items: { label: string; value: string; create?: boolean }[] = shown.map((o) => ({ label: labels[o] ?? o, value: o }))
    if (creatable && query && !all.includes(query)) items.push({ label: t('common.createOption', { name: query }), value: query, create: true })
    return items
  }, [suggestions, value, query, creatable, labels, t])

  useEffect(() => {
    if (!open) return
    const away = (e: MouseEvent) => { if (!root.current?.contains(e.target as Node)) setOpen(false) }
    document.addEventListener('mousedown', away)
    return () => document.removeEventListener('mousedown', away)
  }, [open])

  const toggle = (v: string) => {
    onChange(value.includes(v) ? value.filter((x) => x !== v) : [...value, v])
    setDraft('')
    setActive(-1)
    input.current?.focus()
  }
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      setOpen(true)
      if (options.length > 0) setActive((a) => (e.key === 'ArrowDown' ? (a + 1) % options.length : (a <= 0 ? options.length : a) - 1))
    } else if (e.key === 'Enter' || e.key === ',') {
      const pick = options[active] ?? (query ? options.find((o) => o.value === query) ?? options.find((o) => o.create) : undefined)
      // Enter in an empty field still submits the form around it.
      if (!pick && e.key === 'Enter') return
      e.preventDefault()
      if (pick) toggle(pick.value)
    } else if (e.key === 'Escape' && open) {
      e.stopPropagation()
      e.nativeEvent.stopImmediatePropagation()
      setOpen(false)
    } else if (e.key === 'Backspace' && draft === '' && value.length > 0) {
      onChange(value.slice(0, -1))
    }
  }

  return (
    <div ref={root} className={`chipsin${disabled ? ' chipsin--off' : ''}`} onClick={() => !disabled && input.current?.focus()}>
      {value.map((v) => (
        <span key={v} className="tag chipsin__tag">
          {labels[v] ?? v}
          {!disabled && (
            <button type="button" className="chipsin__x" aria-label={t('common.remove', { name: v })} onClick={() => onChange(value.filter((x) => x !== v))}>
              <Icon name="x" size={12} strokeWidth={2.5} />
            </button>
          )}
        </span>
      ))}
      <input
        ref={input} className="chipsin__input" aria-label={label} placeholder={value.length === 0 ? placeholder : undefined}
        role="combobox" aria-expanded={open} aria-controls={listId} aria-autocomplete="list"
        value={draft} disabled={disabled} autoComplete="off" spellCheck={false}
        onChange={(e) => { setDraft(e.target.value); setOpen(true); setActive(e.target.value.trim() ? 0 : -1) }}
        onFocus={() => setOpen(true)} onKeyDown={onKey}
      />
      {open && !disabled && (
        <ul id={listId} className="chipsin__list" role="listbox" aria-multiselectable="true" aria-label={label}>
          {options.length === 0 && <li className="chipsin__empty muted">{t('common.noOptions')}</li>}
          {options.map((o, i) => {
            const on = !o.create && value.includes(o.value)
            return (
              <li
                key={o.value} role="option" aria-selected={on}
                className={`chipsin__opt${i === active ? ' is-active' : ''}${o.create ? ' is-create' : ''}`}
                // Keep the focus in the field: the list stays open for the next pick.
                onMouseDown={(e) => e.preventDefault()} onMouseEnter={() => setActive(i)} onClick={() => toggle(o.value)}
              >
                <span className="chipsin__check" aria-hidden="true">{on && <Icon name="check" size={14} strokeWidth={2.4} />}{o.create && <Icon name="plus" size={14} />}</span>
                {o.label}
              </li>
            )
          })}
        </ul>
      )}
    </div>
  )
}
