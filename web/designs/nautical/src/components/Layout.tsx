import { useQuery } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { NavLink, Outlet } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { useAuth } from '../auth'
import { languages } from '../i18n'
import { Icon, Logo, type IconName } from './Icon'
import { ToastProvider } from './Toast'

type Theme = 'light' | 'dark'

function currentTheme(): Theme {
  return document.documentElement.dataset.theme === 'dark' ? 'dark' : 'light'
}

function initials(name: string): string {
  const parts = name.split(/[\s@._-]+/).filter(Boolean)
  return ((parts[0]?.[0] ?? '?') + (parts[1]?.[0] ?? '')).toUpperCase()
}

export function Layout() {
  const { t, i18n } = useTranslation()
  const auth = useAuth()
  const [theme, setTheme] = useState<Theme>(currentTheme)
  const email = auth.status === 'signedIn' ? (auth.user.profile.email ?? auth.user.profile.sub) : ''

  useEffect(() => {
    document.documentElement.dataset.theme = theme
    localStorage.setItem('proacd.theme', theme)
  }, [theme])

  // What needs a person is counted next to the pages where it can be dealt with.
  const apps = useQuery({ queryKey: ['applications'], queryFn: api.applications, refetchInterval: 10_000 })
  const pipelines = useQuery({ queryKey: ['pipelines'], queryFn: api.pipelines, refetchInterval: 10_000 })
  const outOfSync = (apps.data ?? []).filter((a) => a.status?.syncStatus === 'OutOfSync').length
  const waiting = (pipelines.data ?? []).flatMap((p) => p.status?.stages ?? []).filter((s) => s.phase === 'WaitingApproval').length

  const nav: { to: string; icon: IconName; label: string; count?: number }[] = [
    { to: '/overview', icon: 'overview', label: t('nav.overview') },
    { to: '/applications', icon: 'apps', label: t('nav.applications'), count: outOfSync },
    { to: '/pipelines', icon: 'pipelines', label: t('nav.pipelines'), count: waiting },
    { to: '/clusters', icon: 'clusters', label: t('nav.clusters') },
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
          </nav>
          <div className="rail__foot">
            <div className="rail__tools">
              <label className="select">
                <span className="sr-only">{t('common.language')}</span>
                <Icon name="globe" size={16} />
                <select
                  value={languages.find((l) => i18n.resolvedLanguage === l.code)?.code ?? 'en'}
                  onChange={(e) => void i18n.changeLanguage(e.target.value)}
                >
                  {languages.map((l) => (
                    <option key={l.code} value={l.code}>{l.label}</option>
                  ))}
                </select>
              </label>
              <button
                className="icon-btn"
                onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}
                aria-label={theme === 'dark' ? t('common.lightTheme') : t('common.darkTheme')}
              >
                <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={16} />
              </button>
            </div>
            {auth.status === 'signedIn' && (
              <div className="who">
                <span className="who__avatar" aria-hidden="true">{initials(email)}</span>
                <div className="who__id">
                  <strong>{email}</strong>
                </div>
                <button className="icon-btn" onClick={auth.signOut} aria-label={t('common.signOut')} title={t('common.signOut')}>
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
