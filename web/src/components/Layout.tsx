import { NavLink, Outlet } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useAuth } from '../auth'
import { languages } from '../i18n'

export function Layout() {
  const { t, i18n } = useTranslation()
  const auth = useAuth()
  const email = auth.status === 'signedIn' ? (auth.user.profile.email ?? auth.user.profile.sub) : ''

  return (
    <div className="shell">
      <header className="topbar">
        <div className="brand">
          <span className="logo" aria-hidden="true" />
          <strong>{t('app.name')}</strong>
        </div>
        <nav aria-label="Main">
          <NavLink to="/applications">{t('nav.applications')}</NavLink>
          <NavLink to="/pipelines">{t('nav.pipelines')}</NavLink>
          <NavLink to="/clusters">{t('nav.clusters')}</NavLink>
        </nav>
        <div className="spacer" />
        <label className="lang">
          <span className="sr-only">{t('common.language')}</span>
          <select
            value={languages.find((l) => i18n.resolvedLanguage === l.code)?.code ?? 'en'}
            onChange={(e) => void i18n.changeLanguage(e.target.value)}
          >
            {languages.map((l) => (
              <option key={l.code} value={l.code}>
                {l.label}
              </option>
            ))}
          </select>
        </label>
        {auth.status === 'signedIn' && (
          <div className="user">
            <span className="muted">{email}</span>
            <button className="link" onClick={auth.signOut}>
              {t('common.signOut')}
            </button>
          </div>
        )}
      </header>
      <main>
        <Outlet />
      </main>
    </div>
  )
}
