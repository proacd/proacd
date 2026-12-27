import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { ChipsInput } from '../components/ChipsInput'
import { Dialog } from '../components/Dialog'
import { Icon } from '../components/Icon'
import { SSHKeyDialog } from '../components/SSHKeyDialog'
import { useToast } from '../components/Toast'
import { Page } from '../components/Page'
import { Empty, ErrorBox, Loading } from '../components/State'
import type { Registry, SSHKey } from '../types'

export function RegistryDialog({ registry, onClose }: { registry?: Registry; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const [name, setName] = useState(registry?.name ?? '')
  const [host, setHost] = useState(registry?.host ?? '')
  const [allowed, setAllowed] = useState(registry?.projects ?? [])
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [removing, setRemoving] = useState(false)
  // A saved token is not kept for another address.
  const needsToken = !registry || host.trim().toLowerCase() !== registry.host
  const done = () => { void qc.invalidateQueries({ queryKey: ['registries'] }); onClose() }
  const save = useMutation({
    mutationFn: () => {
      const body = { host: host.trim(), projects: allowed, username: username.trim() || undefined, password: password.trim() || undefined }
      return registry ? api.updateRegistry(registry.name, body) : api.createRegistry({ ...body, name: name.trim() })
    },
    onSuccess: done,
  })
  const remove = useMutation({ mutationFn: () => api.deleteRegistry(registry!.name), onSuccess: done })

  if (removing) {
    return (
      <Dialog key="remove" title={t('registries.delete')} onClose={() => setRemoving(false)} onSubmit={() => remove.mutate()}
        submitLabel={t('registries.delete')} danger busy={remove.isPending} error={remove.error}>
        <p>{t('registries.deleteText', { name: registry!.name })}</p>
      </Dialog>
    )
  }
  return (
    <Dialog key="form" title={registry ? t('registries.editTitle', { name: registry.name }) : t('registries.new')} onClose={onClose}
      onSubmit={() => save.mutate()} busy={save.isPending} error={save.error}
      extra={registry && <button type="button" className="btn btn--small" onClick={() => setRemoving(true)}><Icon name="trash" size={14} />{t('registries.delete')}</button>}>
      {!registry && (
        <label className="field">
          <span>{t('registries.name')}</span>
          <input required pattern="[a-z0-9]([a-z0-9\\-]*[a-z0-9])?" maxLength={40} placeholder="gitlab" value={name} onChange={(e) => setName(e.target.value)} />
        </label>
      )}
      <label className="field">
        <span>{t('registries.host')}</span>
        <input required placeholder="registry.gitlab.com" value={host} onChange={(e) => setHost(e.target.value)} autoCapitalize="none" spellCheck={false} />
        <small className="muted">{t('registries.hostHint')}</small>
      </label>
      <label className="field">
        <span>{t('registries.username')}</span>
        <input required={needsToken || password !== ''} value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" spellCheck={false} />
      </label>
      <label className="field">
        <span>{t('registries.token')}</span>
        <input type="password" required={needsToken || username !== ''} value={password} onChange={(e) => setPassword(e.target.value)}
          autoComplete="new-password" placeholder={needsToken ? '' : t('registries.tokenKept')} />
        <small className="muted">{t('registries.tokenHint')}</small>
      </label>
      <div className="field">
        <span>{t('registries.projects')}</span>
        <ChipsInput value={allowed} onChange={setAllowed} label={t('registries.projects')} creatable={false}
          suggestions={(projects.data ?? []).map((p) => p.metadata.name)} />
        <small className="muted">{t('registries.projectsHint')}</small>
      </div>
    </Dialog>
  )
}

export function Registries() {
  const { t } = useTranslation()
  const q = useQuery({ queryKey: ['registries'], queryFn: api.registries })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  const [editing, setEditing] = useState<Registry | 'new' | null>(null)
  const admin = Boolean(me.data?.admin)
  const toast = useToast()
  const keys = useQuery({ queryKey: ['ssh-keys'], queryFn: api.sshKeys, enabled: admin })
  const [editingKey, setEditingKey] = useState<SSHKey | 'new' | null>(null)
  const copy = (text: string) => void navigator.clipboard?.writeText(text).then(() => toast(t('sshKeys.copied')))

  return (
    <Page
      eyebrow={t('nav.access')} title={t('credentials.title')}
      actions={admin && (
        <>
          <button className="btn" onClick={() => setEditingKey('new')}><Icon name="plus" size={16} />{t('sshKeys.new')}</button>
          <button className="btn btn--primary" onClick={() => setEditing('new')}><Icon name="plus" size={16} />{t('registries.new')}</button>
        </>
      )}
    >
      <h2>{t('registries.title')}</h2>
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data?.length === 0 && <div className="panel"><Empty title={t('registries.noneYet')}>{t('registries.noneYetHint')}</Empty></div>}
      <div className="cards cards--wide">
        {(q.data ?? []).map((r) => (
          <article key={r.name} className="panel cluster">
            <div className="cluster__top">
              <div className="repo__id">
                <h2 className="cluster__name">{r.name}</h2>
                <div className="cluster__id mono repo__url">{r.host}</div>
              </div>
            </div>
            <dl className="facts">
              <div className="fact"><dt>{t('registries.projects')}</dt><dd>{r.projects.join(', ') || t('registries.noProject')}</dd></div>
            </dl>
            {admin && (
              <div className="repo__actions">
                <button className="btn btn--small" onClick={() => setEditing(r)}><Icon name="edit" size={14} />{t('common.edit')}</button>
              </div>
            )}
          </article>
        ))}
      </div>
      {admin && (
        <>
          <h2>{t('sshKeys.title')}</h2>
          {keys.isError && <ErrorBox error={keys.error} onRetry={() => void keys.refetch()} />}
          {keys.data?.length === 0 && <div className="panel"><Empty title={t('sshKeys.noneYet')}>{t('sshKeys.noneYetHint')}</Empty></div>}
          <div className="cards cards--wide">
            {(keys.data ?? []).map((k) => (
              <article key={k.name} className="panel cluster">
                <div className="cluster__top">
                  <div className="repo__id">
                    <h2 className="cluster__name">{k.name}</h2>
                    <div className="cluster__id mono repo__url" title={k.publicKey}>{k.publicKey}</div>
                  </div>
                </div>
                <dl className="facts">
                  <div className="fact"><dt>{t('nav.repositories')}</dt><dd>{k.repositories.join(', ') || t('sshKeys.noRepository')}</dd></div>
                </dl>
                <div className="repo__actions">
                  {k.publicKey && <button className="btn btn--small" onClick={() => copy(k.publicKey!)}>{t('sshKeys.copyPublic')}</button>}
                  <button className="btn btn--small" onClick={() => setEditingKey(k)}><Icon name="edit" size={14} />{t('common.edit')}</button>
                </div>
              </article>
            ))}
          </div>
        </>
      )}
      {editingKey && <SSHKeyDialog sshKey={editingKey === 'new' ? undefined : editingKey} onClose={() => setEditingKey(null)} />}
      {editing && <RegistryDialog registry={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
    </Page>
  )
}
