import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { RepositoryInput, RepositoryRef } from '../types'
import { Dialog } from './Dialog'
import { Icon } from './Icon'
import { SelectInput } from './SelectInput'
import { SSHKeyDialog } from './SSHKeyDialog'
import { SSHKeyField } from './SSHKeyField'
import { useToast } from './Toast'
import { WebhookPanel } from './WebhookPanel'

interface Props {
  /** The repository being edited; without it the dialog creates one. */
  repository?: RepositoryRef
  namespace?: string
  /** Told the repository that was just created, by a form that opened this dialog to have one more to choose. */
  onCreated?: (created: RepositoryRef) => void
  onClose: () => void
}

/** An address reached over SSH: ssh://… or user@host:path. */
export const isSSH = (url: string) => /^ssh:\/\//i.test(url.trim()) || /^[\w.-]+@[\w.-]+:[^\s/]/.test(url.trim()) || /^[\w.-]+@[\w.-]+:\//.test(url.trim())

/** Creates a repository, or changes its address, host and credentials. The saved credentials are never shown. */
export function RepositoryDialog({ repository, namespace = 'default', onCreated, onClose }: Props) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const [name, setName] = useState(repository?.name ?? '')
  const [url, setUrl] = useState(repository?.url ?? '')
  const [provider, setProvider] = useState(repository?.provider ?? '')
  const [apiURL, setApiURL] = useState(repository?.apiURL ?? '')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [token, setToken] = useState('')
  const [sshKey, setSshKey] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [knownHosts, setKnownHosts] = useState('')
  // Two ways to sign in over HTTPS: a token, or a user name and password.
  const [kind, setKind] = useState<'token' | 'password'>('token')
  const [secret, setSecret] = useState(repository?.secret ?? '')
  const [remove, setRemove] = useState(false)
  const [insecure, setInsecure] = useState(repository?.insecureSkipTLSVerify ?? false)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [sharedKey, setSharedKey] = useState(repository?.sshKey ?? '')
  const [newKey, setNewKey] = useState(false)

  const ssh = isSSH(url)
  // A saved key takes the place of anything typed here.
  const shared = ssh ? sharedKey : ''
  const credentials: RepositoryInput['credentials'] = ssh
    ? { sshPrivateKey: sshKey.trim() ? `${sshKey.trim()}\n` : undefined, passphrase: passphrase || undefined, knownHosts: knownHosts.trim() || undefined }
    : kind === 'token'
      ? { username: username.trim() || undefined, token: token || undefined }
      : { username: username.trim() || undefined, password: password || undefined }
  const typed = !shared && Object.values(credentials).some(Boolean)
  const done = (message: string) => {
    void qc.invalidateQueries({ queryKey: ['repositories'] })
    toast(message)
    onClose()
  }
  const body = (): RepositoryInput => ({
    spec: {
      // What this form does not edit (the type) stays as it is.
      type: repository?.type, url: url.trim(), provider: provider || undefined, apiURL: apiURL.trim() || undefined,
      insecureSkipTLSVerify: !ssh && insecure ? true : undefined, secret: shared ? undefined : secret.trim() || undefined,
      sshKey: shared || undefined,
    },
    credentials: typed ? credentials : undefined,
    removeCredentials: remove && !typed && !shared ? true : undefined,
    resourceVersion: repository?.resourceVersion,
  })
  const save = useMutation({
    mutationFn: () => repository
      ? api.updateRepository(repository.namespace, repository.name, body())
      : api.createRepository(namespace, { ...body(), name: name.trim() }),
    onSuccess: (saved) => {
      if (!repository) {
        qc.setQueryData<RepositoryRef[]>(['repositories'], (old) => old && [...old, saved])
        onCreated?.(saved)
      }
      done(t(repository ? 'repos.saved' : 'repos.created', { name: saved.name }))
    },
  })
  const del = useMutation({
    mutationFn: () => api.deleteRepository(repository!.namespace, repository!.name),
    onSuccess: () => done(t('repos.deleted', { name: repository!.name })),
  })

  if (confirmDelete && repository) {
    return (
      <Dialog
        title={t('repos.deleteTitle', { name: repository.name })} onClose={() => setConfirmDelete(false)}
        onSubmit={() => del.mutate()} submitLabel={t('common.delete')} danger busy={del.isPending} error={del.error}
      >
        <p className="muted">{t('repos.deleteText')}</p>
      </Dialog>
    )
  }

  const keeps = repository?.hasCredentials && !repository.sshKey && !remove
  return (
    <>
    <Dialog
      wide busy={save.isPending} error={save.error} onClose={onClose} onSubmit={() => save.mutate()}
      title={repository ? t('repos.editTitle', { name: repository.name }) : t('repos.newTitle')}
      submitLabel={repository ? t('common.save') : t('repos.create')}
      extra={repository && (
        <button type="button" className="btn btn--small" onClick={() => setConfirmDelete(true)}><Icon name="trash" size={15} />{t('repos.delete')}</button>
      )}
    >
      {!repository && (
        <label className="field">
          <span>{t('repos.name')}</span>
          <input value={name} onChange={(e) => setName(e.target.value)} required maxLength={63} pattern="[a-z0-9]([\-a-z0-9]*[a-z0-9])?" autoCapitalize="none" spellCheck={false} />
          <small className="muted">{t('repos.nameHint')}</small>
        </label>
      )}
      <label className="field">
        <span>{t('repos.url')}</span>
        <input value={url} onChange={(e) => setUrl(e.target.value)} required placeholder="https://gitlab.com/acme/app.git" spellCheck={false} autoCapitalize="none" />
        <small className="muted">{ssh ? t('repos.urlHintSSH') : t('repos.urlHint')}</small>
      </label>
      <div className="fields fields--2">
        <div className="field">
          <span>{t('repos.provider')}</span>
          <SelectInput
            label={t('repos.provider')} value={provider} onChange={setProvider}
            options={[{ value: '', label: t('repos.providerAuto') }, { value: 'github', label: 'GitHub' }, { value: 'gitlab', label: 'GitLab' }]}
          />
          <small className="muted">{t('repos.providerHint')}</small>
        </div>
        <label className="field">
          <span>{t('repos.apiURL')}</span>
          <input value={apiURL} onChange={(e) => setApiURL(e.target.value)} type="url" placeholder="https://gitlab.example.com" spellCheck={false} autoCapitalize="none" />
          <small className="muted">{t('repos.apiURLHint')}</small>
        </label>
      </div>

      <fieldset className="field field--group">
        <legend>{t('repos.credentials')}</legend>
        {keeps && !typed && (
          <p className="muted">{repository?.managedCredentials ? t('repos.credentialsSaved') : t('repos.credentialsSecret', { name: repository?.secret ?? '' })}</p>
        )}
        {ssh && <SSHKeyField value={sharedKey} onChange={setSharedKey} onNew={() => setNewKey(true)} />}
        {shared ? null : ssh ? (
          <>
            <label className="field">
              <span>{t('repos.sshKey')}</span>
              <textarea className="mono" rows={5} required={Boolean(repository?.sshKey)} value={sshKey} onChange={(e) => setSshKey(e.target.value)} spellCheck={false} autoComplete="off" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" />
              <small className="muted">{t('repos.sshKeyHint')}</small>
            </label>
            <label className="field">
              <span>{t('repos.passphrase')}</span>
              <input type="password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} autoComplete="new-password" />
              <small className="muted">{t('repos.passphraseHint')}</small>
            </label>
            <label className="field">
              <span>{t('repos.knownHosts')}</span>
              <textarea className="mono" rows={3} value={knownHosts} onChange={(e) => setKnownHosts(e.target.value)} spellCheck={false} autoComplete="off" placeholder="git.example.com ssh-ed25519 AAAA…" />
              <small className="muted">{t('repos.knownHostsHint')}</small>
            </label>
          </>
        ) : (
          <>
            <label className="check">
              <input type="radio" name="kind" checked={kind === 'token'} onChange={() => setKind('token')} />
              <span>{t('repos.kindToken')}<small className="muted"> {t('repos.kindTokenHint')}</small></span>
            </label>
            <label className="check">
              <input type="radio" name="kind" checked={kind === 'password'} onChange={() => setKind('password')} />
              <span>{t('repos.kindPassword')}</span>
            </label>
            <div className="fields fields--2">
              <label className="field">
                <span>{t('repos.username')}</span>
                <input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" spellCheck={false} autoCapitalize="none" />
                <small className="muted">{kind === 'token' ? t('repos.usernameHint') : ''}</small>
              </label>
              {kind === 'token' ? (
                <label className="field">
                  <span>{t('repos.token')}</span>
                  <input type="password" value={token} onChange={(e) => setToken(e.target.value)} autoComplete="new-password" />
                  <small className="muted">{t('repos.tokenHint')}</small>
                </label>
              ) : (
                <label className="field">
                  <span>{t('repos.password')}</span>
                  <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" />
                </label>
              )}
            </div>
          </>
        )}
        <small className="muted">{shared ? t('sshKeys.sharedHint') : repository?.hasCredentials && !repository.sshKey ? t('repos.credentialsKeep') : t('repos.credentialsNever')}</small>
        {repository?.hasCredentials && !shared && (
          <label className="check"><input type="checkbox" checked={remove} onChange={(e) => setRemove(e.target.checked)} /><span>{t('repos.removeCredentials')}</span></label>
        )}
        {!shared && (
          <label className="field">
            <span>{t('repos.secret')}</span>
            <input value={secret} onChange={(e) => setSecret(e.target.value)} placeholder="my-repository-secret" spellCheck={false} autoCapitalize="none" disabled={typed} />
            <small className="muted">{ssh ? t('repos.secretHintSSH') : t('repos.secretHint')}</small>
          </label>
        )}
      </fieldset>

      {repository && <WebhookPanel repository={repository} />}

      {!ssh && (
        <label className="check">
          <input type="checkbox" checked={insecure} onChange={(e) => setInsecure(e.target.checked)} />
          <span>{t('repos.insecure')}<small className="muted"> {t('repos.insecureHint')}</small></span>
        </label>
      )}
    </Dialog>
    {newKey && <SSHKeyDialog onClose={() => setNewKey(false)} onCreated={(k) => setSharedKey(k.name)} />}
    </>
  )
}
