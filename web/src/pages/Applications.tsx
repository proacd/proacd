import { useQuery } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import type { ReactNode } from 'react'
import { api } from '../api'
import { ApplicationDialog } from '../components/ApplicationDialog'
import { NewApplicationDialog } from '../components/NewApplicationDialog'
import { ServiceDialog } from '../components/ServiceDialog'
import { Badge } from '../components/Badge'
import { Icon } from '../components/Icon'
import { ProjectIcon } from '../components/ProjectIcon'
import { Page } from '../components/Page'
import { Empty, ErrorBox, Loading } from '../components/State'
import { PauseButton, PausedChip } from '../components/PauseButton'
import { SyncButton } from '../components/SyncButton'
import { ago, countApps, shortRevision } from '../format'
import { appKey, buildUnits, environmentLabel, type Unit, runningCommit } from '../units'
import type { Application } from '../types'

type View = 'tiles' | 'list'

/** One word for the whole application: the thing that most needs attention wins. */
function overall(a: Application): { tone: 'good' | 'warn' | 'bad' | 'move' | 'muted'; status: string } {
  const health = a.status?.healthStatus
  const sync = a.status?.syncStatus
  if (health === 'Degraded' || health === 'Missing') return { tone: 'bad', status: health }
  if (!health || health === 'Unknown' || !sync || sync === 'Unknown') return { tone: 'muted', status: 'Unknown' }
  if (sync === 'OutOfSync') return { tone: 'warn', status: 'OutOfSync' }
  if (health === 'Progressing') return { tone: 'move', status: 'Progressing' }
  return { tone: 'good', status: 'Healthy' }
}

const pageSize = 12
const rank = { bad: 0, muted: 1, warn: 2, move: 3, good: 4 }

function SortMenu({ value, onChange }: { value: Sort; onChange: (s: Sort) => void }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  const options: Sort[] = ['status', 'name', 'recent', 'oldest']
  const labels: Record<Sort, string> = {
    status: t('apps.sortStatus'), name: t('apps.sortName'), recent: t('apps.sortRecent'), oldest: t('apps.sortOldest'),
  }

  useEffect(() => {
    if (!open) return
    const close = (e: MouseEvent) => { if (!root.current?.contains(e.target as Node)) setOpen(false) }
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { setOpen(false); root.current?.querySelector('button')?.focus() }
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        const items = [...root.current!.querySelectorAll<HTMLElement>('[role=menuitemradio]')]
        const i = items.indexOf(document.activeElement as HTMLElement)
        items[(i + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]?.focus()
      }
    }
    document.addEventListener('mousedown', close)
    document.addEventListener('keydown', key)
    root.current?.querySelector<HTMLElement>('[aria-checked=true]')?.focus()
    return () => { document.removeEventListener('mousedown', close); document.removeEventListener('keydown', key) }
  }, [open])

  return (
    <div className="sortmenu" ref={root}>
      <button
        className={`icon-tab${value !== 'status' ? ' icon-tab--on' : ''}`}
        aria-haspopup="menu" aria-expanded={open}
        aria-label={`${t('apps.sort')}: ${labels[value]}`} data-tip={`${t('apps.sort')}: ${labels[value]}`}
        onClick={() => setOpen(!open)}
      >
        <Icon name="sort" size={16} />
      </button>
      {open && (
        <div className="menu" role="menu" aria-label={t('apps.sort')}>
          <div className="menu__title">{t('apps.sort')}</div>
          {options.map((o) => (
            <button
              key={o} role="menuitemradio" aria-checked={value === o} className="menu__item"
              onClick={() => { onChange(o); setOpen(false); root.current?.querySelector('button')?.focus() }}
            >
              <span className="menu__check">{value === o && <Icon name="check" size={14} />}</span>
              {labels[o]}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return <div className="tile__row"><dt>{label}</dt><dd>{children}</dd></div>
}

type Sort = 'status' | 'name' | 'recent' | 'oldest'

type Filter = 'all' | 'outOfSync' | 'unhealthy' | 'progressing'

const matches: Record<Filter, (a: Application) => boolean> = {
  all: () => true,
  outOfSync: (a) => a.status?.syncStatus === 'OutOfSync',
  unhealthy: (a) => a.status?.healthStatus === 'Degraded' || a.status?.healthStatus === 'Missing',
  progressing: (a) => a.status?.healthStatus === 'Progressing',
}

export function Applications() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const canCreate = Boolean(me.data?.admin || me.data?.projects.some((p) => p.permissions.includes('admin')))
  // Creating starts by choosing the way, then opens the form of that way.
  const [creating, setCreating] = useState<'choose' | 'repository' | 'managed' | null>(null)
  const config = useQuery({ queryKey: ['config-repository'], queryFn: api.configRepository })
  const [text, setText] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [view, setViewState] = useState<View>(() => (localStorage.getItem('proacd.apps.view') === 'list' ? 'list' : 'tiles'))
  const setView = (v: View) => { localStorage.setItem('proacd.apps.view', v); setViewState(v) }
  const q = useQuery({ queryKey: ['applications'], queryFn: api.applications })

  const all = q.data ?? []
  const counts = countApps(all)
  const tabs: { id: Filter; label: string; n: number }[] = [
    { id: 'all', label: t('apps.filterAll'), n: counts.total },
    { id: 'outOfSync', label: t('status.OutOfSync'), n: counts.outOfSync },
    { id: 'unhealthy', label: t('overview.unhealthy'), n: counts.unhealthy },
    { id: 'progressing', label: t('status.Progressing'), n: counts.progressing },
  ]
  const [group, setGroupState] = useState(() => localStorage.getItem('proacd.apps.group') !== '0')
  const setGroup = (g: boolean) => { localStorage.setItem('proacd.apps.group', g ? '1' : '0'); setGroupState(g) }
  const needle = text.trim().toLowerCase()
  // The default puts whatever is not healthy first, so a long list never hides a problem.
  const [sort, setSort] = useState<Sort>('status')
  const byName = (x: Application, y: Application) => x.metadata.name.localeCompare(y.metadata.name)
  const synced = (a: Application) => new Date(a.status?.lastSyncedAt ?? 0).getTime()
  const comparators: Record<Sort, (x: Application, y: Application) => number> = {
    status: (x, y) => rank[overall(x).tone] - rank[overall(y).tone] || byName(x, y),
    name: byName,
    recent: (x, y) => synced(y) - synced(x) || byName(x, y),
    oldest: (x, y) => synced(x) - synced(y) || byName(x, y),
  }
  const items = all
    .filter((a) =>
      matches[filter](a) &&
      `${a.metadata.namespace}/${a.metadata.name} ${a.spec.project} ${a.spec.destination.cluster}`.toLowerCase().includes(needle),
    )
    .sort(comparators[sort])
  // One card for each application, with its environments. A filter or a search that finds one of them shows it whole.
  const pipelines = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines })
  const units = buildUnits(all, pipelines.data ?? [], config.data?.connected ? config.data.name : undefined)
  const unitOf = new Map(units.flatMap((u) => u.apps.map((a) => [appKey(a), u] as const)))
  const matching = [...new Set(items.map((a) => unitOf.get(appKey(a))!))]
  const [collapsed, setCollapsed] = useState<string[]>(() => {
    try { return JSON.parse(localStorage.getItem('proacd.apps.collapsed') ?? '[]') as string[] } catch { return [] }
  })
  const toggle = (project: string) => {
    const next = collapsed.includes(project) ? collapsed.filter((x) => x !== project) : [...collapsed, project]
    localStorage.setItem('proacd.apps.collapsed', JSON.stringify(next))
    setCollapsed(next)
  }
  // The order of the projects is the user's own, kept in this browser.
  const [order, setOrderState] = useState<string[]>(() => {
    try { return JSON.parse(localStorage.getItem('proacd.apps.order') ?? '[]') as string[] } catch { return [] }
  })
  const setOrder = (next: string[]) => {
    localStorage.setItem('proacd.apps.order', JSON.stringify(next))
    setOrderState(next)
  }
  const [dragging, setDragging] = useState<string | null>(null)
  const [over, setOver] = useState<{ key: string; after: boolean } | null>(null)
  const [announce, setAnnounce] = useState('')
  const handles = useRef(new Map<string, HTMLButtonElement>())
  const [limits, setLimits] = useState<Record<string, number>>({})
  const visible = <T,>(key: string, rows: T[]) => rows.slice(0, limits[key] ?? pageSize)
  const more = (key: string, rows: unknown[]) => {
    const shown = Math.min(limits[key] ?? pageSize, rows.length)
    if (shown >= rows.length) return null
    return (
      <button className="btn more" onClick={() => setLimits({ ...limits, [key]: shown + pageSize })}>
        {t('apps.showMore', { count: Math.min(pageSize, rows.length - shown), left: rows.length - shown })}
      </button>
    )
  }

  const hrefOf = (a: Application) => `/applications/${a.metadata.namespace}/${a.metadata.name}`
  // The environment that most needs attention speaks for the application.
  const worstOf = (u: Unit) => [...u.apps].sort((x, y) => rank[overall(x).tone] - rank[overall(y).tone])[0]

  const unitTile = (u: Unit) => {
    const worst = overall(worstOf(u))
    return (
      <article key={u.key} className={`panel tile tile--${worst.tone}`}>
        <header className="tile__head">
          <ProjectIcon name={u.project} size={34} />
          <div className="tile__id">
            <Link className="tile__name" to={hrefOf(u.apps[0])}>{u.name}</Link>
            <div className="tile__project">{u.project}</div>
          </div>
          <span className={`beacon beacon--${worst.tone}`}><span className="beacon__dot" aria-hidden="true" />{t(`status.${worst.status}`)}</span>
        </header>
        <ul className="envs">
          {u.apps.map((a) => {
            const state = overall(a)
            const stage = u.pipeline?.status?.stages?.find((x) => x.name === u.pipeline?.spec.stages.find((s) => s.environment === a.spec.environment)?.name)
            return (
              <li key={appKey(a)} className="envs__row">
                <Link className="envs__name" to={hrefOf(a)}>{environmentLabel(a)}</Link>
                <span className="pennant">{shortRevision(runningCommit(a))}</span>
                <span className={`beacon beacon--${stage?.phase === 'WaitingApproval' ? 'warn' : state.tone}`}>
                  <span className="beacon__dot" aria-hidden="true" />{t(`status.${stage?.phase === 'WaitingApproval' ? 'WaitingApproval' : state.status}`)}
                </span>
                <SyncButton app={a} compact />
              </li>
            )
          })}
        </ul>
        <footer className="tile__foot">
          <Link className="btn btn--small" to={hrefOf(u.apps[0])}>{t('apps.details')}</Link>
        </footer>
      </article>
    )
  }

  const body = (rows: Unit[]) =>
    view === 'tiles' ? (
      <div className="tiles">
        {rows.map((u) => {
          if (u.apps.length > 1) return unitTile(u)
          const a = u.apps[0]
          const href = hrefOf(a)
          const s = a.spec.source
          return (
            <article key={`${a.metadata.namespace}/${a.metadata.name}`} className={`panel tile tile--${overall(a).tone}`}>
              <header className="tile__head">
                <ProjectIcon name={a.spec.project} size={34} />
                <div className="tile__id">
                  <Link className="tile__name" to={href}>{a.metadata.name}</Link>
                  <div className="tile__project">{a.spec.project}</div>
                </div>
                <span className={`beacon beacon--${overall(a).tone}`}>
                  <span className="beacon__dot" aria-hidden="true" />
                  {t(`status.${overall(a).status}`)}
                </span>
              </header>
              <dl className="tile__rows">
                <Row label={t('apps.destination')}>{a.spec.destination.cluster} <span className="muted">/ {a.spec.destination.namespace ?? '–'}</span></Row>
                <Row label={t('common.revision')}><span className="pennant" title={`${s.repository} · ${s.path ?? '/'} @ ${s.targetRevision ?? 'HEAD'}`}>{shortRevision(runningCommit(a))}</span> <span className="muted">· {ago(a.status?.lastSyncedAt, i18n.language)}</span></Row>
              </dl>
              <footer className="tile__foot">
                <SyncButton app={a} tile />
                <PauseButton app={a} compact />
                <PausedChip app={a} />
                <Link className="btn btn--small" to={href}>{t('apps.details')}</Link>
              </footer>
            </article>
          )
        })}
      </div>
    ) : (
      <div className="panel list">
        <table>
          <thead>
            <tr>
              <th scope="col">{t('common.name')}</th>
              <th scope="col">{t('apps.destination')}</th>
              <th scope="col">{t('apps.syncStatus')}</th>
              <th scope="col">{t('apps.health')}</th>
              <th scope="col">{t('common.revision')}</th>
              <th scope="col">{t('apps.lastSynced')}</th>
              <th scope="col"><span className="sr-only">{t('common.actions')}</span></th>
            </tr>
          </thead>
          <tbody>
            {rows.flatMap((u) => u.apps).map((a) => (
              <tr key={`${a.metadata.namespace}/${a.metadata.name}`} onClick={() => navigate(`/applications/${a.metadata.namespace}/${a.metadata.name}`)}>
                <td>
                  <Link className="list__name" to={`/applications/${a.metadata.namespace}/${a.metadata.name}`} onClick={(e) => e.stopPropagation()}>
                    {a.metadata.name}
                  </Link>
                  <div className="list__sub">{a.spec.project}</div>
                </td>
                <td>
                  <span className="dest">{a.spec.destination.cluster}<Icon name="arrow" size={13} />{a.spec.destination.namespace ?? '–'}</span>
                </td>
                <td><Badge status={a.status?.syncStatus ?? 'Unknown'} /> <PausedChip app={a} /></td>
                <td><Badge status={a.status?.healthStatus ?? 'Unknown'} /></td>
                <td><span className="pennant">{shortRevision(runningCommit(a))}</span></td>
                <td className="muted">{ago(a.status?.lastSyncedAt, i18n.language)}</td>
                <td style={{ textAlign: 'right' }}><PauseButton app={a} compact /> <SyncButton app={a} compact /></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    )

  const byProject = new Map<string, Unit[]>()
  for (const u of matching) byProject.set(u.project, [...(byProject.get(u.project) ?? []), u])
  const position = (name: string) => { const i = order.indexOf(name); return i < 0 ? Infinity : i }
  const groups = [...byProject.entries()].sort(([x], [y]) => {
    const px = position(x), py = position(y)
    return px === py ? x.localeCompare(y) : px < py ? -1 : 1
  })
  const names = groups.map(([name]) => name)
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
    const from = names.indexOf(name)
    const to = from + by
    if (to < 0 || to >= names.length) return
    place(name, to)
    setAnnounce(t('apps.moved', { project: name, position: to + 1, total: names.length }))
    requestAnimationFrame(() => handles.current.get(name)?.focus())
  }

  return (
    <Page
      eyebrow={t('nav.fleet')} title={t('apps.title')}
      actions={canCreate && (
        <>
          <button className="btn btn--primary" onClick={() => setCreating('choose')}><Icon name="plus" size={16} />{t('apps.form.new')}</button>
        </>
      )}
    >
      <div className="filters">
        <div className="tabs" role="group" aria-label={t('apps.filter')}>
          {tabs.map((x) => (
            <button key={x.id} className="tab" aria-pressed={filter === x.id} onClick={() => setFilter(x.id)}>
              {x.label}<span className="tab__n">{x.n}</span>
            </button>
          ))}
        </div>
        <div className="views" role="group" aria-label={t('apps.view')}>
          <button className="views__opt" aria-pressed={view === 'tiles'} aria-label={t('apps.viewTiles')} data-tip={t('apps.viewTiles')} onClick={() => setView('tiles')}><Icon name="tiles" size={16} /></button>
          <button className="views__opt" aria-pressed={view === 'list'} aria-label={t('apps.viewList')} data-tip={t('apps.viewList')} onClick={() => setView('list')}><Icon name="list" size={16} /></button>
        </div>
        <button
          className="icon-tab" aria-pressed={group} onClick={() => setGroup(!group)}
          aria-label={t('apps.groupByProject')} data-tip={t('apps.groupByProject')}
        >
          <Icon name="folder" size={16} />
        </button>
        {group && order.length > 0 && (
          <button className="icon-tab" onClick={() => setOrder([])} aria-label={t('apps.resetOrder')} data-tip={t('apps.resetOrder')}>
            <Icon name="reset" size={15} />
          </button>
        )}
        <SortMenu value={sort} onChange={setSort} />
        <label className="search">
          <span className="sr-only">{t('apps.search')}</span>
          <Icon name="search" size={16} />
          <input type="search" value={text} placeholder={t('apps.search')} onChange={(e) => setText(e.target.value)} />
        </label>
      </div>

      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data && items.length === 0 && (
        <div className="panel"><Empty title={all.length === 0 ? t('apps.noneYet') : t('apps.noMatch')}>{all.length === 0 ? t('apps.noneYetHint') : undefined}</Empty></div>
      )}
      {items.length > 0 && !group && <>{body(visible('*', matching))}{more('*', matching)}</>}
      <p className="sr-only" role="status" aria-live="polite">{announce}</p>
      {items.length > 0 && group && groups.map(([project, rows]) => {
        const open = !collapsed.includes(project)
        const c = countApps(rows.flatMap((u) => u.apps))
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
                <span className="group__n">{rows.length}</span>
                <span className="group__state">
                  {c.unhealthy > 0 && <span className="group__flag group__flag--bad"><i className="tone-bad" />{c.unhealthy}</span>}
                  {c.outOfSync > 0 && <span className="group__flag group__flag--warn"><i className="tone-warn" />{c.outOfSync}</span>}
                </span>
              </button>
            </h2>
            {open && <>{body(visible(project, rows))}{more(project, rows)}</>}
          </section>
        )
      })}
      {creating === 'choose' && (
        <NewApplicationDialog connected={Boolean(config.data?.connected)} onClose={() => setCreating(null)}
          onManaged={() => setCreating('managed')} onRepository={() => setCreating('repository')} />
      )}
      {creating === 'repository' && <ApplicationDialog onClose={() => setCreating(null)} />}
      {creating === 'managed' && <ServiceDialog onClose={() => setCreating(null)} />}
    </Page>
  )
}
