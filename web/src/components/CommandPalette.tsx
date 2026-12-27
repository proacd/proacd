import { useQuery } from '@tanstack/react-query'
import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'
import { api } from '../api'
import { environmentLabel } from '../units'
import { Icon, type IconName } from './Icon'

export interface Command {
  to: string
  icon: IconName
  label: string
  /** Tells apart things with the same name, and can be searched too. */
  hint?: string
  group: string
}

/** Without accents and capitals, so that "aplicacoes" finds "Aplicações". */
const plain = (text: string) => text.normalize('NFD').replace(/\p{Diacritic}/gu, '').toLowerCase()

/** Those where every word typed appears, the ones whose name starts with what was typed first. */
function search(commands: Command[], query: string) {
  const words = plain(query).split(/\s+/).filter(Boolean)
  if (words.length === 0) return commands
  const starts = (c: Command) => (plain(c.label).startsWith(words[0]) ? 0 : 1)
  return commands
    .filter((c) => { const text = plain(`${c.label} ${c.hint ?? ''} ${c.group}`); return words.every((w) => text.includes(w)) })
    .sort((a, b) => starts(a) - starts(b))
}

/** Goes anywhere from the keyboard: the pages of the menu, and each application, project and pipeline. */
export function CommandPalette({ pages, onClose }: { pages: Command[]; onClose: () => void }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const listId = useId()
  const list = useRef<HTMLUListElement>(null)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const apps = useQuery({ queryKey: ['applications'], queryFn: api.applications })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const pipelines = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines })

  const commands: Command[] = [
    ...pages,
    ...(apps.data ?? []).map((a): Command => ({
      to: `/applications/${a.metadata.namespace}/${a.metadata.name}`, icon: 'apps', label: a.metadata.name,
      hint: [a.spec.project, environmentLabel(a)].filter(Boolean).join(' · '), group: t('nav.applications'),
    })),
    ...(projects.data ?? []).map((p): Command => ({
      to: `/projects/${p.metadata.namespace}/${p.metadata.name}`, icon: 'folder', label: p.metadata.name, group: t('nav.projects'),
    })),
    ...(pipelines.data ?? []).map((p): Command => ({
      to: `/pipelines#${p.metadata.namespace}/${p.metadata.name}`, icon: 'pipelines', label: p.metadata.name,
      hint: p.spec.project, group: t('nav.pipelines'),
    })),
  ]
  const found = search(commands, query)
  const current = Math.min(active, found.length - 1)

  // The focus goes back to where it was when the palette closes.
  useEffect(() => {
    const before = document.activeElement as HTMLElement | null
    return () => before?.focus()
  }, [])
  useEffect(() => {
    list.current?.querySelector('[aria-selected="true"]')?.scrollIntoView?.({ block: 'nearest' })
  }, [current])

  const go = (c: Command) => { onClose(); navigate(c.to) }
  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (found.length > 0) setActive((current + (e.key === 'ArrowDown' ? 1 : found.length - 1)) % found.length)
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (found[current]) go(found[current])
    } else if (e.key === 'Escape') {
      e.preventDefault()
      onClose()
    } else if (e.key === 'Tab') {
      e.preventDefault()
    }
  }

  return (
    <div className="overlay palette" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose() }}>
      <div className="palette__box" role="dialog" aria-modal="true" aria-label={t('palette.title')}>
        <div className="palette__search">
          <Icon name="search" size={18} />
          <input
            autoFocus role="combobox" aria-label={t('palette.title')} aria-expanded aria-controls={listId} aria-autocomplete="list"
            aria-activedescendant={found[current] ? `${listId}-${current}` : undefined}
            placeholder={t('palette.placeholder')} value={query} autoComplete="off" spellCheck={false}
            onChange={(e) => { setQuery(e.target.value); setActive(0) }} onKeyDown={onKey}
          />
          <kbd>esc</kbd>
        </div>
        <ul ref={list} id={listId} className="palette__list" role="listbox" aria-label={t('palette.title')}>
          {found.length === 0 && <li className="palette__empty muted" role="presentation">{t('common.noOptions')}</li>}
          {found.map((c, i) => (
            <li
              key={`${c.to}/${c.label}`} id={`${listId}-${i}`} role="option" aria-selected={i === current}
              className="palette__item" onMouseDown={(e) => e.preventDefault()} onMouseMove={() => setActive(i)} onClick={() => go(c)}
            >
              <Icon name={c.icon} size={16} />
              <span className="palette__label">{c.label}</span>
              {c.hint && <span className="palette__hint">{c.hint}</span>}
              <span className="palette__group">{c.group}</span>
            </li>
          ))}
        </ul>
      </div>
    </div>
  )
}
