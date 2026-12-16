import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Icon } from './Icon'

/** The frame every page shares: what it is, what it is called, and what can be done here. */
export function Page({ eyebrow, title, back, actions, children }: {
  eyebrow?: string
  title: string
  back?: { to: string; label: string }
  actions?: ReactNode
  children: ReactNode
}) {
  useTranslation()
  return (
    <div className="page">
      <header>
        {back && (
          <Link to={back.to} className="crumb"><Icon name="back" size={15} />{back.label}</Link>
        )}
        <div className="head">
          <div>
            {eyebrow && <div className="eyebrow">{eyebrow}</div>}
            <h1 className="title">{title}</h1>
          </div>
          {actions && <div className="head__actions">{actions}</div>}
        </div>
      </header>
      {children}
    </div>
  )
}
