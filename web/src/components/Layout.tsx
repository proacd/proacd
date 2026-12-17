import { useQuery } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { NavLink, Outlet } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { useAuth } from '../auth'
import { languages } from '../i18n'
import { Icon, Logo, type IconName } from './Icon'
import { SelectInput } from './SelectInput'
import { ToastProvider } from './Toast'

type Theme = 'light' | 'dark' | 'system'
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
  const apps = useQuery({ queryKey: ['applications'], queryFn: api.applications, refetchInterval: 10_000 })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const pipelines = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines, refetchInterval: 10_000 })
  const outOfSync = (apps.data ?? []).filter((a) => a.status?.syncStatus === 'OutOfSync').length
  const waiting = (pipelines.data ?? []).flatMap((p) => p.status?.stages ?? []).filter((s) => s.phase === 'WaitingApproval').length

  const nav: { to: string; icon: IconName; label: string; count?: number }[] = [
    { to: '/overview', icon: 'overview', label: t('nav.overview') },
    { to: '/applications', icon: 'apps', label: t('nav.applications'), count: outOfSync },
    { to: '/pipelines', icon: 'pipelines', label: t('nav.pipelines'), count: waiting },
    { to: '/clusters', icon: 'clusters', label: t('nav.clusters') },
    // The administrators of the hub change repositories; those of a project see which ones its applications may use.
    ...(me.data?.admin || me.data?.projects.some((p) => p.permissions.includes('admin'))
      ? [{ to: '/repositories', icon: 'git' as IconName, label: t('nav.repositories') }, { to: '/environments', icon: 'layers' as IconName, label: t('nav.environments') }]
      : []),
  ]
  const access: typeof nav = [
    { to: '/projects', icon: 'folder', label: t('nav.projects') },
    { to: '/users', icon: 'users', label: t('nav.users') },
    ...(me.data?.admin ? [{ to: '/groups', icon: 'shield' as IconName, label: t('nav.groups') }] : []),
  ]

  return (
    <ToastProvider>
      <div className="shell">
        <aside className="rail">
          <div className="brand">
            <Logo />
            <span className="brand__name">Proa<span>CD</span></span>
          </div>
          <nav className="nav" aria-label={t('nav.main')}>
            <span className="nav__label">{t('nav.fleet')}</span>
            {nav.map((n) => (
              <NavLink key={n.to} to={n.to} className="nav__link">
                <Icon name={n.icon} />
                {n.label}
                {n.count ? <span className="nav__count" aria-label={t('nav.needAttention', { count: n.count })}>{n.count}</span> : null}
              </NavLink>
            ))}
            <span className="nav__label nav__label--next">{t('nav.access')}</span>
            {access.map((n) => (
              <NavLink key={n.to} to={n.to} className="nav__link">
                <Icon name={n.icon} />
                {n.label}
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
    </ToastProvider>
  )
}
