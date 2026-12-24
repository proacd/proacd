import { useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Icon } from './Icon'
import { ProjectIcon } from './ProjectIcon'

export interface ProjectGroup {
  project: string
  count: number
  /** How many in the group are broken, and how many need a look. */
  bad?: number
  warn?: number
  children: ReactNode
}

const stored = (key: string): string[] => {
  try { return JSON.parse(localStorage.getItem(key) ?? '[]') as string[] } catch { return [] }
}

/** The order of the projects is the user's own, kept in this browser and the same on every page grouped by them. */
export function useProjectOrder() {
  const [order, setOrderState] = useState<string[]>(() => stored('proacd.apps.order'))
  const setOrder = (next: string[]) => {
    localStorage.setItem('proacd.apps.order', JSON.stringify(next))
    setOrderState(next)
  }
  return [order, setOrder] as const
}

/** Sections by project that can be minimized, and dragged (or moved with the arrow keys) into another order. */
export function ProjectGroups({ groups: given, order, setOrder, collapsedKey }: {
  groups: ProjectGroup[]
  order: string[]
  setOrder: (next: string[]) => void
  /** Where this page keeps which projects are minimized. */
  collapsedKey: string
}) {
  const { t } = useTranslation()
  const [collapsed, setCollapsed] = useState<string[]>(() => stored(collapsedKey))
  const toggle = (project: string) => {
    const next = collapsed.includes(project) ? collapsed.filter((x) => x !== project) : [...collapsed, project]
    localStorage.setItem(collapsedKey, JSON.stringify(next))
    setCollapsed(next)
  }
  const [dragging, setDragging] = useState<string | null>(null)
  const [over, setOver] = useState<{ key: string; after: boolean } | null>(null)
  const [announce, setAnnounce] = useState('')
  const handles = useRef(new Map<string, HTMLButtonElement>())

  const position = (name: string) => { const i = order.indexOf(name); return i < 0 ? Infinity : i }
  const groups = [...given].sort((x, y) => {
    const px = position(x.project), py = position(y.project)
    return px === py ? x.project.localeCompare(y.project) : px < py ? -1 : 1
  })
  const names = groups.map((g) => g.project)
  const place = (name: string, to: number) => {
    const rest = names.filter((x) => x !== name)
    rest.splice(Math.max(0, Math.min(to, rest.length)), 0, name)
    setOrder([...rest, ...order.filter((x) => !rest.includes(x))])
  }
  const dropOn = (target: string, after: boolean) => {
    if (!dragging || dragging === target) return
    const rest = names.filter((x) => x !== dragging)
    place(dragging, rest.indexOf(target) + (after ? 1 : 0))
  }
  const nudge = (name: string, by: number) => {
    const to = names.indexOf(name) + by
    if (to < 0 || to >= names.length) return
    place(name, to)
    setAnnounce(t('apps.moved', { project: name, position: to + 1, total: names.length }))
    requestAnimationFrame(() => handles.current.get(name)?.focus())
  }

  return (
    <>
      <p className="sr-only" role="status" aria-live="polite">{announce}</p>
      {groups.map(({ project, count, bad = 0, warn = 0, children }) => {
        const open = !collapsed.includes(project)
        return (
          <section
            key={project}
            className={`group${dragging === project ? ' group--dragging' : ''}${over?.key === project ? (over.after ? ' group--after' : ' group--before') : ''}`}
            aria-label={project}
            onDragOver={(e) => {
              if (!dragging || dragging === project) return
              e.preventDefault()
              const r = e.currentTarget.getBoundingClientRect()
              setOver({ key: project, after: e.clientY > r.top + r.height / 2 })
            }}
            onDrop={(e) => { e.preventDefault(); dropOn(project, over?.after ?? false); setDragging(null); setOver(null) }}
          >
            <h2 className="group__head">
              <button
                className="group__grip"
                ref={(el) => { if (el) handles.current.set(project, el); else handles.current.delete(project) }}
                draggable
                aria-label={t('apps.reorder', { project })}
                data-tip-align="start" data-tip={t('apps.reorderHint')}
                onDragStart={(e) => {
                  setDragging(project)
                  e.dataTransfer.effectAllowed = 'move'
                  e.dataTransfer.setData('text/plain', project)
                  const head = e.currentTarget.closest('h2')
                  if (head) e.dataTransfer.setDragImage(head, 16, 16)
                }}
                onDragEnd={() => { setDragging(null); setOver(null) }}
                onKeyDown={(e) => {
                  if (e.key === 'ArrowUp') { e.preventDefault(); nudge(project, -1) }
                  if (e.key === 'ArrowDown') { e.preventDefault(); nudge(project, 1) }
                }}
              >
                <Icon name="grip" size={16} strokeWidth={3} />
              </button>
              <button className="group__toggle" aria-expanded={open} onClick={() => toggle(project)} data-tip-align="start" data-tip={open ? t('apps.collapse') : t('apps.expand')}>
                <Icon name="chevron" size={16} className={open ? 'group__chev group__chev--open' : 'group__chev'} />
                <ProjectIcon name={project} size={26} />
                <span className="group__name">{project}</span>
                <span className="group__n">{count}</span>
                <span className="group__state">
                  {bad > 0 && <span className="group__flag group__flag--bad"><i className="tone-bad" />{bad}</span>}
                  {warn > 0 && <span className="group__flag group__flag--warn"><i className="tone-warn" />{warn}</span>}
                </span>
              </button>
            </h2>
            {open && children}
          </section>
        )
      })}
    </>
  )
}
