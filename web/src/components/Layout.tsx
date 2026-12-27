import { useQuery } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { NavLink, Outlet, useMatch } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { useAuth } from '../auth'
import { languages } from '../i18n'
import { CommandPalette, type Command } from './CommandPalette'
import { Icon, Logo, type IconName } from './Icon'
import { SelectInput } from './SelectInput'
import { ToastProvider } from './Toast'

type Theme = 'light' | 'dark' | 'system'
const isMac = /Mac|iPhone|iPad/.test(navigator.userAgent)
const themes: { id: Theme; icon: IconName; label: string }[] = [
  { id: 'light', icon: 'sun', label: 'common.themeLight' },
  { id: 'system', icon: 'monitor', label: 'common.themeSystem' },
  { id: 'dark', icon: 'moon', label: 'common.themeDark' },
]

function storedTheme(): Theme {
  const v = localStorage.getItem('proacd.theme')
  return v === 'light' || v === 'dark' ? v : 'system'
}

function initials(name: string): string {
  const parts = name.split(/[\s@._-]+/).filter(Boolean)
  return ((parts[0]?.[0] ?? '?') + (parts[1]?.[0] ?? '')).toUpperCase()
}

export function Layout() {
  const { t, i18n } = useTranslation()
  const auth = useAuth()
  const [theme, setTheme] = useState<Theme>(storedTheme)
  // The menu can shrink to its icons; the choice stays in the browser.
  const [slim, setSlim] = useState(() => localStorage.getItem('proacd.rail') === 'slim')
  const [moving, setMoving] = useState(false)
  const toggleRail = () => {
    setMoving(true)
    setTimeout(() => setMoving(false), 350)
    setSlim((v) => { localStorage.setItem('proacd.rail', v ? 'wide' : 'slim'); return !v })
  }
  const [palette, setPalette] = useState(false)
  // Cmd+K on a Mac, Ctrl+K elsewhere. Not over an open dialog: going elsewhere would lose what was typed there.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key.toLowerCase() !== 'k' || !(isMac ? e.metaKey : e.ctrlKey)) return
      if (document.querySelector('.overlay:not(.palette)')) return
      e.preventDefault()
      setPalette((v) => !v)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
  const email = auth.status === 'signedIn' ? (auth.user.profile.email ?? auth.user.profile.sub) : ''

  // "System" follows the operating system, and keeps following it while the page is open.
  useEffect(() => {
    localStorage.setItem('proacd.theme', theme)
    const media = matchMedia('(prefers-color-scheme: dark)')
    const apply = () => {
      document.documentElement.dataset.theme = theme === 'system' ? (media.matches ? 'dark' : 'light') : theme
    }
    apply()
    if (theme !== 'system') return
    media.addEventListener('change', apply)
    return () => media.removeEventListener('change', apply)
  }, [theme])

  // What needs a person is counted next to the pages where it can be dealt with.
  const apps = useQuery({ queryKey: ['applications'], queryFn: api.applications })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const pipelines = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines })
  const outOfSync = (apps.data ?? []).filter((a) => a.status?.syncStatus === 'OutOfSync').length
  const waitingIn = (project?: string) => (pipelines.data ?? [])
    .filter((p) => !project || p.spec.project === project)
    .flatMap((p) => p.status?.stages ?? []).filter((s) => s.phase === 'WaitingApproval').length
  // Pipelines, environments and repositories belong to a project: they show up under it once it is open.
  const open = useMatch('/projects/:namespace/:name/*')?.params

  const nav: { to: string; icon: IconName; label: string; count?: number }[] = [
    { to: '/overview', icon: 'overview', label: t('nav.overview') },
    { to: '/applications', icon: 'apps', label: t('nav.applications'), count: outOfSync },
    { to: '/pipelines', icon: 'pipelines', label: t('nav.pipelines'), count: waitingIn() },
  ]
  const fleet: typeof nav = [
    { to: '/projects', icon: 'folder', label: t('nav.projects') },
    { to: '/clusters', icon: 'clusters', label: t('nav.clusters') },
  ]
  const at = (section: string) => `/projects/${open?.namespace}/${open?.name}/${section}`
  const sections: typeof nav = open
    ? [
        { to: at('environments'), icon: 'layers', label: t('nav.environments') },
        { to: at('pipelines'), icon: 'pipelines', label: t('nav.pipelines'), count: waitingIn(open.name) },
      ]
    : []
  const access: typeof nav = [
    { to: '/users', icon: 'users', label: t('nav.users') },
    ...(me.data?.admin ? [{ to: '/groups', icon: 'shield' as IconName, label: t('nav.groups') }, { to: '/repositories', icon: 'git' as IconName, label: t('nav.repositories') }, { to: '/registries', icon: 'layers' as IconName, label: t('nav.credentials') }, { to: '/notifications', icon: 'anchor' as IconName, label: t('notify.title') }] : []),
  ]

  const pages: Command[] = [...nav, ...fleet, ...sections, ...access].map((n) => ({ to: n.to, icon: n.icon, label: n.label, group: t('palette.pages') }))

  return (
    <ToastProvider>
      <div className={`shell${slim ? ' shell--slim' : ''}${moving ? ' shell--moving' : ''}`}>
        <aside className="rail">
          <div className="brand">
            <Logo />
            <span className="brand__name">Proa<span>CD</span></span>
            <button className="icon-btn brand__toggle" onClick={toggleRail} aria-pressed={slim} aria-label={t(slim ? 'nav.expand' : 'nav.collapse')} title={t(slim ? 'nav.expand' : 'nav.collapse')}>
              <Icon name="panel" size={16} />
            </button>
          </div>
          <button type="button" className="rail__search" onClick={() => setPalette(true)} aria-keyshortcuts={isMac ? 'Meta+K' : 'Control+K'} title={slim ? t('palette.open') : undefined} aria-label={t('palette.open')}>
            <Icon name="search" size={16} />
            <span>{t('palette.open')}</span>
            <kbd>{isMac ? '⌘K' : 'Ctrl K'}</kbd>
          </button>
          <nav className="nav" aria-label={t('nav.main')}>
            <span className="nav__label">{t('nav.fleet')}</span>
            {[...nav, ...fleet.slice(0, 1)].map((n) => (
              <NavLink key={n.to} to={n.to} className="nav__link" title={slim ? n.label : undefined}>
                <Icon name={n.icon} />
                <span className="nav__text">{n.label}</span>
                {n.count ? <span className="nav__count" aria-label={t('nav.needAttention', { count: n.count })}>{n.count}</span> : null}
              </NavLink>
            ))}
            {sections.length > 0 && (
              <div className="nav__sub" role="group" aria-label={open?.name}>
                <span className="nav__sublink nav__sublink--title"><span className="nav__text">{open?.name}</span></span>
                {sections.map((s) => (
                  <NavLink key={s.to} to={s.to} className="nav__sublink" title={slim ? s.label : undefined}>
                    <Icon name={s.icon} size={15} />
                    <span className="nav__text">{s.label}</span>
                    {s.count ? <span className="nav__count" aria-label={t('nav.needAttention', { count: s.count })}>{s.count}</span> : null}
                  </NavLink>
                ))}
              </div>
            )}
            {fleet.slice(1).map((n) => (
              <NavLink key={n.to} to={n.to} className="nav__link" title={slim ? n.label : undefined}>
                <Icon name={n.icon} />
                <span className="nav__text">{n.label}</span>
              </NavLink>
            ))}
            <span className="nav__label nav__label--next">{t('nav.access')}</span>
            {access.map((n) => (
              <NavLink key={n.to} to={n.to} className="nav__link" title={slim ? n.label : undefined}>
                <Icon name={n.icon} />
                <span className="nav__text">{n.label}</span>
              </NavLink>
            ))}
          </nav>
          <div className="rail__foot">
            <div className="theme" role="group" aria-label={t('common.theme')}>
              {themes.map((x) => (
                <button key={x.id} className="theme__opt" aria-pressed={theme === x.id} aria-label={t(x.label)} data-tip={t(x.label)} onClick={() => setTheme(x.id)}>
                  <Icon name={x.icon} size={15} />
                </button>
              ))}
            </div>
            <div className="rail__tools">
              <SelectInput
                rail up icon={<Icon name="globe" size={16} />} label={t('common.language')}
                value={languages.find((l) => i18n.resolvedLanguage === l.code)?.code ?? 'en'}
                onChange={(code) => void i18n.changeLanguage(code)}
                options={languages.map((l) => ({ value: l.code, label: l.label }))}
              />
            </div>
            {auth.status === 'signedIn' && (
              <div className="who">
                <span className="who__avatar" aria-hidden="true">{initials(email)}</span>
                <div className="who__id">
                  <strong>{email}</strong>
                </div>
                <button className="icon-btn" onClick={auth.signOut} aria-label={t('common.signOut')} data-tip={t('common.signOut')}>
                  <Icon name="out" size={16} />
                </button>
              </div>
            )}
          </div>
        </aside>
        <main className="main">
          <Outlet />
        </main>
      </div>
      {palette && <CommandPalette pages={pages} onClose={() => setPalette(false)} />}
    </ToastProvider>
  )
}
