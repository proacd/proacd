import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { api } from '../api'
import { ChipsInput } from '../components/ChipsInput'
import { Dialog } from '../components/Dialog'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { Empty, ErrorBox, Loading } from '../components/State'
import { useToast } from '../components/Toast'
import type { Group, GroupGrant, HubUser, Project } from '../types'

const PERMISSIONS = ['view', 'sync', 'promote', 'approve', 'admin'] as const

/** Who is in each group and what each group may do in each project. For administrators of the hub. */
export function Groups() {
  const { t } = useTranslation()
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const groups = useQuery({ queryKey: ['groups'], queryFn: api.groups, enabled: me.data?.admin === true, retry: false })
  const users = useQuery({ queryKey: ['hub-users'], queryFn: api.users, enabled: me.data?.admin === true, retry: false })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const [open, setOpen] = useState<{ group?: Group; remove?: boolean } | null>(null)

  return (
    <Page
      eyebrow={t('nav.access')} title={t('groups.title')}
      actions={me.data?.admin && (
        <button className="btn btn--primary" onClick={() => setOpen({})}><Icon name="plus" size={16} />{t('groups.new')}</button>
      )}
    >
      {me.data && !me.data.admin && <div className="panel"><Empty title={t('groups.adminOnly')}>{t('groups.adminOnlyHint')}</Empty></div>}
      {groups.isLoading && <Loading />}
      {groups.isError && <ErrorBox error={groups.error} onRetry={() => void groups.refetch()} />}
      {groups.data && (
        <section className="panel list" aria-labelledby="groups-title">
          <div className="panel__head">
            <h2 className="panel__title" id="groups-title">{t('groups.title')}</h2>
            <span className="muted">{t('groups.count', { count: groups.data.length })}</span>
          </div>
          <p className="muted users__hint">{t('groups.intro')}</p>
          {groups.data.length === 0 && <p className="muted users__hint">{t('groups.none')}</p>}
          {groups.data.length > 0 && (
            <table>
              <thead>
                <tr>
                  <th scope="col">{t('groups.group')}</th>
                  <th scope="col">{t('groups.members')}</th>
                  <th scope="col">{t('groups.access')}</th>
                  <th scope="col"><span className="sr-only">{t('users.actions')}</span></th>
                </tr>
              </thead>
              <tbody>
                {groups.data.map((g) => (
                  <tr key={g.name}>
                    <td>
                      <span className="you__name">{g.name}</span>
                      {g.admin && <span className="tag tag--accent acct__you">{t('users.admin')}</span>}
                    </td>
                    <td><span className="chips">{g.members.map((m) => <span key={m} className="tag">{m}</span>)}{g.members.length === 0 && <span className="muted">–</span>}</span></td>
                    <td>
                      <span className="chips">
                        {g.access.map((a) => (
                          <span key={`${a.namespace}/${a.project}/${a.role}`} className="tag" title={`${a.permissions.map((p) => t(`users.perm.${p}`)).join(', ')}${a.environments.length ? ` · ${a.environments.join(', ')}` : ''}`}>
                            {a.project}: {a.permissions.map((p) => t(`users.perm.${p}`)).join(', ')}
                          </span>
                        ))}
                        {g.access.length === 0 && <span className="muted">{g.admin ? t('groups.everything') : '–'}</span>}
                      </span>
                    </td>
                    <td className="acct__actions">
                      <button className="icon-tab" data-tip={t('users.edit')} aria-label={`${t('users.edit')}: ${g.name}`} onClick={() => setOpen({ group: g })}><Icon name="edit" size={15} /></button>
                      <button className="icon-tab" data-tip={g.admin ? t('groups.adminKept') : t('users.delete')} aria-label={`${t('users.delete')}: ${g.name}`} disabled={g.admin} onClick={() => setOpen({ group: g, remove: true })}><Icon name="trash" size={15} /></button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </section>
      )}
      {open && !open.remove && (
        <GroupDialog group={open.group} users={users.data ?? []} projects={projects.data ?? []} groups={groups.data ?? []} onClose={() => setOpen(null)} />
      )}
      {open?.remove && open.group && <DeleteDialog group={open.group} onClose={() => setOpen(null)} />}
    </Page>
  )
}

type Row = { key: string; namespace: string; project: string; permissions: string[]; environments: string[] }

function GroupDialog({ group, users, projects, groups, onClose }: { group?: Group; users: HubUser[]; projects: Project[]; groups: Group[]; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const [name, setName] = useState(group?.name ?? '')
  const [members, setMembers] = useState(group?.members ?? [])
  const [rows, setRows] = useState<Row[]>(() =>
    (group?.access ?? []).filter((a) => !a.shared).map((a) => ({ key: `${a.namespace}/${a.project}`, namespace: a.namespace, project: a.project, permissions: a.permissions, environments: a.environments })),
  )
  const environments = useQuery({ queryKey: ['environments'], queryFn: api.environments })
  const shared = (group?.access ?? []).filter((a) => a.shared)
  const taken = new Set(rows.map((r) => r.key))
  const free = projects.filter((p) => !taken.has(`${p.metadata.namespace}/${p.metadata.name}`))
  const exists = !group && groups.some((g) => g.name === name.trim())

  const save = useMutation({
    mutationFn: () => api.saveGroup(group?.name ?? name.trim(), {
      members,
      access: rows.map<GroupGrant>((r) => ({ namespace: r.namespace, project: r.project, permissions: r.permissions, environments: r.environments })),
    }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['groups'] })
      void qc.invalidateQueries({ queryKey: ['hub-users'] })
      void qc.invalidateQueries({ queryKey: ['projects'] })
      void qc.invalidateQueries({ queryKey: ['me'] })
      toast(t('groups.saved', { name: group?.name ?? name.trim() }))
      onClose()
    },
  })
  const setRow = (i: number, patch: Partial<Row>) => setRows(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  const toggle = (i: number, p: string) =>
    setRow(i, { permissions: rows[i].permissions.includes(p) ? rows[i].permissions.filter((x) => x !== p) : [...rows[i].permissions, p] })

  return (
    <Dialog
      wide busy={save.isPending} onClose={onClose} onSubmit={() => (exists ? undefined : save.mutate())}
      error={exists ? new Error(t('groups.exists', { name: name.trim() })) : save.error}
      title={group ? t('groups.editTitle', { name: group.name }) : t('groups.newTitle')}
      submitLabel={group ? t('common.save') : t('groups.create')}
    >
      {!group && (
        <label className="field">
          <span>{t('groups.name')}</span>
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={253} autoCapitalize="none" spellCheck={false} />
          <small className="muted">{t('groups.nameHint')}</small>
        </label>
      )}
      <div className="field">
        <span>{t('groups.members')}</span>
        <ChipsInput value={members} onChange={setMembers} label={t('groups.members')} suggestions={users.map((u) => u.name)} creatable={false} placeholder={t('groups.membersPlaceholder')} />
        <small className="muted">{t('groups.membersHint')}</small>
      </div>
      <div className="field">
        <span>{t('groups.access')}</span>
        <small className="muted">{t('groups.accessHint')}</small>
        {rows.map((r, i) => (
          <fieldset key={r.key} className="rolebox">
            <legend className="sr-only">{r.project}</legend>
            <div className="rolebox__head">
              <strong>{r.project}</strong>
              <button type="button" className="icon-tab" data-tip={t('groups.removeAccess')} aria-label={`${t('groups.removeAccess')}: ${r.project}`} onClick={() => setRows(rows.filter((_, j) => j !== i))}><Icon name="trash" size={14} /></button>
            </div>
            <div className="perms">
              {PERMISSIONS.map((p) => (
                <label key={p} className="check">
                  <input type="checkbox" checked={r.permissions.includes(p)} onChange={() => toggle(i, p)} />
                  <span>{t(`users.perm.${p}`)}</span>
                </label>
              ))}
            </div>
            <div className="field">
              <span>{t('projects.roleEnvironments')}</span>
              <ChipsInput
                value={r.environments} onChange={(e) => setRow(i, { environments: e })} label={`${t('projects.roleEnvironments')} ${r.project}`}
                suggestions={(environments.data ?? []).filter((e) => e.spec.project === r.project).map((e) => e.metadata.name)}
                placeholder={t('projects.roleEnvironmentsPlaceholder')}
              />
            </div>
          </fieldset>
        ))}
        {free.length > 0 && (
          <label className="field addaccess">
            <span className="sr-only">{t('groups.addAccess')}</span>
            <select
              value="" aria-label={t('groups.addAccess')}
              onChange={(e) => {
                const p = free.find((x) => `${x.metadata.namespace}/${x.metadata.name}` === e.target.value)
                if (p) setRows([...rows, { key: e.target.value, namespace: p.metadata.namespace, project: p.metadata.name, permissions: ['view'], environments: [] }])
              }}
            >
              <option value="">{t('groups.addAccess')}</option>
              {free.map((p) => <option key={`${p.metadata.namespace}/${p.metadata.name}`} value={`${p.metadata.namespace}/${p.metadata.name}`}>{p.metadata.name}</option>)}
            </select>
          </label>
        )}
        {shared.length > 0 && (
          <p className="muted">
            {t('groups.sharedHint')}{' '}
            {shared.map((a, i) => (
              <span key={`${a.namespace}/${a.project}/${a.role}`}>{i > 0 && ', '}<Link to={`/projects/${a.namespace}/${a.project}`}>{a.project} ({a.role})</Link></span>
            ))}
          </p>
        )}
      </div>
    </Dialog>
  )
}

function DeleteDialog({ group, onClose }: { group: Group; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const remove = useMutation({
    mutationFn: () => api.deleteGroup(group.name),
    onSuccess: () => {
      for (const k of ['groups', 'hub-users', 'projects', 'me']) void qc.invalidateQueries({ queryKey: [k] })
      toast(t('groups.deleted', { name: group.name }))
      onClose()
    },
  })
  return (
    <Dialog title={t('groups.deleteTitle', { name: group.name })} onClose={onClose} onSubmit={() => remove.mutate()} submitLabel={t('common.delete')} danger busy={remove.isPending} error={remove.error}>
      <p className="muted">{t('groups.deleteText', { members: group.members.length, projects: new Set(group.access.map((a) => a.project)).size })}</p>
    </Dialog>
  )
}
