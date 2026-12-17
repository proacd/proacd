import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { HubUser, UserInput } from '../types'
import { ChipsInput } from './ChipsInput'
import { Dialog } from './Dialog'
import { Icon } from './Icon'
import { ErrorBox, Loading } from './State'
import { useToast } from './Toast'

type Open =
  | { kind: 'new' }
  | { kind: 'edit'; user: HubUser }
  | { kind: 'reset'; user: HubUser }
  | { kind: 'delete'; user: HubUser }
  | { kind: 'shown'; name: string; password: string; secret: string }

/** The people who sign in to the hub with a password, for the administrators who manage them. */
export function Accounts({ me }: { me: string }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const [open, setOpen] = useState<Open | null>(null)
  const accounts = useQuery({ queryKey: ['hub-users'], queryFn: api.users, retry: false })
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })

  const refresh = () => qc.invalidateQueries({ queryKey: ['hub-users'] })
  const close = () => setOpen(null)

  const save = useMutation({
    mutationFn: async ({ input, existing }: { input: UserInput; existing?: HubUser }) =>
      existing ? api.updateUser(existing.name, input) : api.createUser(input),
    onSuccess: (res, { input, existing }) => {
      void refresh()
      if (existing) {
        toast(t('users.updated', { name: existing.name }))
        return close()
      }
      toast(t('users.created', { name: input.name }))
      const password = (res as { password?: string }).password
      setOpen(password ? { kind: 'shown', name: input.name ?? '', password, secret: `${input.name}-password` } : null)
    },
  })
  const reset = useMutation({
    mutationFn: ({ user, password }: { user: HubUser; password?: string }) => api.resetPassword(user.name, password),
    onSuccess: (res, { user }) => {
      void refresh()
      toast(t('users.passwordChanged', { name: user.name }))
      setOpen(res.password ? { kind: 'shown', name: user.name, password: res.password, secret: user.passwordSecret ?? '' } : null)
    },
  })
  const remove = useMutation({
    mutationFn: (user: HubUser) => api.deleteUser(user.name),
    onSuccess: (_, user) => { void refresh(); toast(t('users.deleted', { name: user.name })); close() },
  })

  // Groups already in use, offered when typing a new one.
  const groups = [...new Set([
    ...(accounts.data ?? []).flatMap((u) => u.groups),
    ...(projects.data ?? []).flatMap((p) => (p.spec.roles ?? []).flatMap((r) => r.groups ?? [])),
  ])].sort()

  const dismiss = () => { save.reset(); reset.reset(); remove.reset(); close() }

  return (
    <section className="panel list" aria-labelledby="accounts-title">
      <div className="panel__head">
        <h2 className="panel__title" id="accounts-title">{t('users.accountsTitle')}</h2>
        <span className="head__actions">
          <span className="muted">{t('users.accountCount', { count: accounts.data?.length ?? 0 })}</span>
          <button className="btn btn--small btn--primary" onClick={() => setOpen({ kind: 'new' })}>
            <Icon name="plus" size={15} />{t('users.new')}
          </button>
        </span>
      </div>
      {accounts.isLoading && <Loading />}
      {accounts.isError && <ErrorBox error={accounts.error} onRetry={() => void accounts.refetch()} />}
      {accounts.data?.length === 0 && <p className="muted users__hint">{t('users.accountsEmpty')}</p>}
      {(accounts.data?.length ?? 0) > 0 && (
        <table>
          <thead>
            <tr>
              <th scope="col">{t('users.account')}</th>
              <th scope="col">{t('users.groups')}</th>
              <th scope="col">{t('users.status')}</th>
              <th scope="col"><span className="sr-only">{t('users.actions')}</span></th>
            </tr>
          </thead>
          <tbody>
            {accounts.data?.map((u) => {
              const tone = u.disabled ? 'muted' : u.ready ? 'good' : 'bad'
              const self = u.name === me
              return (
                <tr key={u.name}>
                  <td>
                    <div className="you__name">{u.displayName || u.name}{self && <span className="tag tag--accent acct__you">{t('users.itsYou')}</span>}</div>
                    <div className="muted">{u.name}{u.email ? ` · ${u.email}` : ''}</div>
                  </td>
                  <td><span className="chips">{u.groups.map((g) => <span key={g} className="tag">{g}</span>)}</span></td>
                  <td title={u.message}>
                    <span className={`chip chip--${tone}`}>
                      <span className="chip__dot" aria-hidden="true" />
                      <span>{u.disabled ? t('users.statusDisabled') : u.ready ? t('users.statusReady') : t('users.statusProblem')}</span>
                    </span>
                  </td>
                  <td className="acct__actions">
                    <button className="icon-tab" data-tip={t('users.edit')} aria-label={`${t('users.edit')}: ${u.name}`} onClick={() => setOpen({ kind: 'edit', user: u })}>
                      <Icon name="edit" size={15} />
                    </button>
                    <button className="icon-tab" data-tip={t('users.resetPassword')} aria-label={`${t('users.resetPassword')}: ${u.name}`} onClick={() => setOpen({ kind: 'reset', user: u })}>
                      <Icon name="lock" size={15} />
                    </button>
                    <button className="icon-tab" data-tip={self ? t('users.cannotDeleteSelf') : t('users.delete')} aria-label={`${t('users.delete')}: ${u.name}`} disabled={self} onClick={() => setOpen({ kind: 'delete', user: u })}>
                      <Icon name="trash" size={15} />
                    </button>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      )}

      {open?.kind === 'new' && (
        <UserDialog
          groups={groups} busy={save.isPending} error={save.error} onClose={dismiss}
          onSave={(input) => save.mutate({ input })}
        />
      )}
      {open?.kind === 'edit' && (
        <UserDialog
          user={open.user} self={open.user.name === me} groups={groups} busy={save.isPending} error={save.error} onClose={dismiss}
          onSave={(input) => save.mutate({ input, existing: open.user })}
        />
      )}
      {open?.kind === 'reset' && (
        <ResetDialog user={open.user} busy={reset.isPending} error={reset.error} onClose={dismiss} onReset={(password) => reset.mutate({ user: open.user, password })} />
      )}
      {open?.kind === 'delete' && (
        <Dialog title={t('users.deleteTitle', { name: open.user.name })} onClose={dismiss} onSubmit={() => remove.mutate(open.user)} submitLabel={t('common.delete')} danger busy={remove.isPending} error={remove.error}>
          <p className="muted">{t('users.deleteText')}</p>
        </Dialog>
      )}
      {open?.kind === 'shown' && <ShownDialog name={open.name} password={open.password} secret={open.secret} onClose={close} />}
    </section>
  )
}

function UserDialog({ user, self, groups, busy, error, onClose, onSave }: {
  user?: HubUser
  self?: boolean
  groups: string[]
  busy: boolean
  error: unknown
  onClose: () => void
  onSave: (u: UserInput) => void
}) {
  const { t } = useTranslation()
  const [name, setName] = useState(user?.name ?? '')
  const [displayName, setDisplayName] = useState(user?.displayName ?? '')
  const [email, setEmail] = useState(user?.email ?? '')
  const [userGroups, setUserGroups] = useState(user?.groups ?? [])
  const [password, setPassword] = useState('')
  const [disabled, setDisabled] = useState(user?.disabled ?? false)

  return (
    <Dialog
      title={user ? t('users.editTitle', { name: user.name }) : t('users.newTitle')} onClose={onClose} busy={busy} error={error}
      submitLabel={user ? t('common.save') : t('users.create')}
      onSubmit={() => onSave({ name: user ? undefined : name.trim(), displayName: displayName.trim(), email: email.trim(), groups: userGroups, disabled, password: user ? undefined : password || undefined })}
    >
      {!user && (
        <label className="field">
          <span>{t('users.name')}</span>
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={63} pattern="[a-z0-9]([\-a-z0-9]*[a-z0-9])?" autoCapitalize="none" spellCheck={false} />
          <small className="muted">{t('users.nameHint')}</small>
        </label>
      )}
      <label className="field">
        <span>{t('users.displayName')}</span>
        <input value={displayName} onChange={(e) => setDisplayName(e.target.value)} maxLength={100} />
      </label>
      <label className="field">
        <span>{t('users.email')}</span>
        <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} maxLength={254} />
      </label>
      <div className="field">
        <span>{t('users.groups')}</span>
        <ChipsInput value={userGroups} onChange={setUserGroups} label={t('users.groups')} suggestions={groups} placeholder={t('users.groupsPlaceholder')} />
        <small className="muted">{t('users.groupsHint')}</small>
      </div>
      {!user && (
        <label className="field">
          <span>{t('users.password')}</span>
          <input type="password" autoComplete="new-password" minLength={8} maxLength={128} value={password} onChange={(e) => setPassword(e.target.value)} />
          <small className="muted">{t('users.passwordHint')}</small>
        </label>
      )}
      {user && (
        <label className="check">
          <input type="checkbox" checked={disabled} disabled={self} onChange={(e) => setDisabled(e.target.checked)} />
          <span>{t('users.disabled')}<small className="muted"> {self ? t('users.cannotDisableSelf') : t('users.disabledHint')}</small></span>
        </label>
      )}
    </Dialog>
  )
}

function ResetDialog({ user, busy, error, onClose, onReset }: {
  user: HubUser
  busy: boolean
  error: unknown
  onClose: () => void
  onReset: (password?: string) => void
}) {
  const { t } = useTranslation()
  const [password, setPassword] = useState('')
  if (user.ownSecret) {
    return (
      <Dialog title={t('users.resetTitle', { name: user.name })} onClose={onClose}>
        <p className="muted">{t('users.ownSecret', { secret: user.passwordSecret })}</p>
      </Dialog>
    )
  }
  return (
    <Dialog
      title={t('users.resetTitle', { name: user.name })} onClose={onClose} busy={busy} error={error}
      submitLabel={password ? t('users.setPassword') : t('users.generate')} onSubmit={() => onReset(password || undefined)}
    >
      <p className="muted">{t('users.resetText')}</p>
      <label className="field">
        <span>{t('users.newPassword')}</span>
        <input type="password" autoComplete="new-password" minLength={8} maxLength={128} value={password} onChange={(e) => setPassword(e.target.value)} />
        <small className="muted">{t('users.passwordHint')}</small>
      </label>
    </Dialog>
  )
}

function ShownDialog({ name, password, secret, onClose }: { name: string; password: string; secret: string; onClose: () => void }) {
  const { t } = useTranslation()
  const [copied, setCopied] = useState(false)
  const copy = () => {
    void navigator.clipboard?.writeText(password).then(() => setCopied(true))
  }
  return (
    <Dialog title={t('users.shownTitle', { name })} onClose={onClose}>
      <p className="muted">{t('users.shownText', { secret })}</p>
      <div className="secret">
        <code className="secret__value" data-testid="generated-password">{password}</code>
        <button type="button" className="btn btn--small" onClick={copy}>
          <Icon name={copied ? 'check' : 'copy'} size={15} />{copied ? t('users.copied') : t('users.copy')}
        </button>
      </div>
    </Dialog>
  )
}
