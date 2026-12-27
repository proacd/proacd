import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Icon } from './Icon'

/** The frame every page shares: what it is, what it is called, and what can be done here. */
export function Page({ eyebrow, title, badge, back, actions, bare, children }: {
  eyebrow?: ReactNode
  title: string
  /** Stands next to the title: which one of several things is being looked at. */
  badge?: ReactNode
  back?: { to: string; label: string }
  actions?: ReactNode
  /** A page inside another one (a tab of a project): no title of its own, only its actions. */
  bare?: boolean
  children: ReactNode
}) {
  useTranslation()
  if (bare) {
    return (
      <div className="page page--bare" aria-label={title} role="region">
        {actions && <div className="head__actions head__actions--bare">{actions}</div>}
        {children}
      </div>
    )
  }
  return (
    <div className="page">
      <header>
        {back && (
          <Link to={back.to} className="crumb"><Icon name="back" size={15} />{back.label}</Link>
        )}
        <div className="head">
          <div>
            {eyebrow && <div className="eyebrow">{eyebrow}</div>}
            <div className="head__title">
              <h1 className="title">{title}</h1>
              {badge}
            </div>
          </div>
          {actions && <div className="head__actions">{actions}</div>}
        </div>
      </header>
      {children}
    </div>
  )
}
