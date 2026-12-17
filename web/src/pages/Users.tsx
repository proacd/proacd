import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { Accounts } from '../components/Accounts'
import { Page } from '../components/Page'
import { ProjectIcon } from '../components/ProjectIcon'
import { ErrorBox, Loading } from '../components/State'

export function Users() {
  const { t } = useTranslation()
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })

  const rows = (projects.data ?? []).flatMap((p) =>
    (p.spec.roles ?? []).map((r) => ({ project: p.metadata.name, role: r })),
  )
  const groups = new Set(rows.flatMap((r) => r.role.groups ?? []))

  return (
    <Page eyebrow={t('nav.access')} title={t('users.title')}>
      {(me.isLoading || projects.isLoading) && <Loading />}
      {me.isError && <ErrorBox error={me.error} onRetry={() => void me.refetch()} />}

      {me.data && (
        <section className="panel you" aria-labelledby="you-title">
          <div className="panel__head"><h2 className="panel__title" id="you-title">{t('users.you')}</h2></div>
          <div className="panel__body">
            <div className="you__id">
              <span className="who__avatar you__avatar" aria-hidden="true">{(me.data.identity.name ?? me.data.identity.email ?? me.data.identity.subject).slice(0, 2).toUpperCase()}</span>
              <div>
                <div className="you__name">{me.data.identity.name ?? me.data.identity.subject}</div>
                <div className="muted">{me.data.identity.email ?? me.data.identity.subject}</div>
              </div>
              {me.data.admin && <span className="tag tag--accent">{t('users.admin')}</span>}
            </div>
            <dl className="facts">
              <div className="fact fact--wide">
                <dt>{t('users.groups')}</dt>
                <dd className="chips">
                  {(me.data.identity.groups ?? []).map((g) => <span key={g} className="tag">{g}</span>)}
                  {(me.data.identity.groups ?? []).length === 0 && '–'}
                </dd>
              </div>
            </dl>
            <h3 className="sub">{t('users.yourAccess')}</h3>
            <ul className="access">
              {me.data.projects.map((p) => (
                <li key={`${p.namespace}/${p.name}`} className="access__row">
                  <span className="access__project"><ProjectIcon name={p.name} size={22} />{p.name}</span>
                  <span className="chips">{p.permissions.map((x) => <span key={x} className="tag">{t(`users.perm.${x}`)}</span>)}</span>
                </li>
              ))}
              {me.data.projects.length === 0 && <li className="muted">{t('users.noAccess')}</li>}
            </ul>
          </div>
        </section>
      )}

      {me.data?.admin && <Accounts me={me.data.identity.subject} />}

      <section className="panel list" aria-labelledby="roles-title">
        <div className="panel__head">
          <h2 className="panel__title" id="roles-title">{t('users.rolesTitle')}</h2>
          <span className="muted">{t('users.groupCount', { count: groups.size })}</span>
        </div>
        {rows.length === 0 ? (
          <p className="muted users__hint">{t('users.rolesHidden')}</p>
        ) : (
          <table>
            <thead>
              <tr>
                <th scope="col">{t('users.groups')}</th>
                <th scope="col">{t('common.project')}</th>
                <th scope="col">{t('users.role')}</th>
                <th scope="col">{t('users.permissions')}</th>
                <th scope="col">{t('users.environments')}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map(({ project, role }) => (
                <tr key={`${project}/${role.name}`}>
                  <td><span className="chips">{(role.groups ?? []).map((g) => <span key={g} className="tag">{g}</span>)}</span></td>
                  <td><span className="access__project"><ProjectIcon name={project} size={22} />{project}</span></td>
                  <td>{role.name}</td>
                  <td><span className="chips">{(role.permissions ?? []).map((x) => <span key={x} className="tag">{t(`users.perm.${x}`)}</span>)}</span></td>
                  <td className="muted">{(role.environments ?? []).join(', ') || t('users.allEnvironments')}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
    </Page>
  )
}
