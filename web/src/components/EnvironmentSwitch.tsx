import type { CSSProperties } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import type { Application } from '../types'
import { appKey, environmentColor, environmentLabel } from '../units'

/**
 * Says which environment the page is about and goes to another one. It stays above the sections, so the
 * configuration or the history of another environment is one click away.
 */
export function EnvironmentSwitch({ apps, current, suffix = '' }: {
  apps: Application[]
  current: Application
  /** The page of the other environment to go to, when not its main one. */
  suffix?: string
}) {
  const { t } = useTranslation()
  return (
    <nav className="envswitch" aria-label={t('unit.viewingEnvironment')}>
      <span className="envswitch__label">{t('unit.viewingEnvironment')}</span>
      {apps.map((a, position) => {
        const environment = environmentLabel(a)
        return (
          <Link key={appKey(a)} className="envswitch__item" style={{ '--env': environmentColor(position) } as CSSProperties}
            aria-current={appKey(a) === appKey(current) ? 'page' : undefined} to={`/applications/${a.metadata.namespace}/${a.metadata.name}${suffix}`}>
            {environment}
          </Link>
        )
      })}
    </nav>
  )
}
