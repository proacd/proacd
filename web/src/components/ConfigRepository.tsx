import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { Dialog } from './Dialog'
import { Icon } from './Icon'
import { isSSH } from './RepositoryDialog'
import { SSHKeyDialog } from './SSHKeyDialog'
import { SSHKeyField } from './SSHKeyField'
import { useToast } from './Toast'

/** The repository ProaCD writes the configuration of applications to: what it is, or how to connect one. */
export function ConfigRepositoryPanel({ admin }: { admin: boolean }) {
  const { t } = useTranslation()
  const q = useQuery({ queryKey: ['config-repository'], queryFn: api.configRepository })
  const [connecting, setConnecting] = useState(false)
  const c = q.data
  if (!c || (!c.connected && !admin)) return null
  return (
    <section className="panel cluster" aria-labelledby="config-repo-title">
      <div className="cluster__top">
        <div className="repo__id">
          <h2 className="cluster__name" id="config-repo-title">{t('managed.repoTitle')}</h2>
          <p className="muted">{c.connected ? t('managed.repoConnected', { name: c.name, branch: c.branch }) : t('managed.repoHint')}</p>
          {c.url && <div className="cluster__id mono repo__url" title={c.url}>{c.url}</div>}
        </div>
        {!c.connected && (
          <button className="btn btn--primary" onClick={() => setConnecting(true)}><Icon name="plus" size={16} />{t('managed.connect')}</button>
        )}
      </div>
      {connecting && <ConnectDialog onClose={() => setConnecting(false)} />}
    </section>
  )
}

function ConnectDialog({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const [url, setUrl] = useState('')
  const [branch, setBranch] = useState('')
  const [username, setUsername] = useState('')
  const [token, setToken] = useState('')
  const [sshKey, setSshKey] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [knownHosts, setKnownHosts] = useState('')
  const ssh = isSSH(url)
  const [sharedKey, setSharedKey] = useState('')
  const [newKey, setNewKey] = useState(false)
  const shared = ssh ? sharedKey : ''

  const connect = useMutation({
    mutationFn: () => api.connectConfigRepository({
      url: url.trim(), branch: branch.trim() || undefined,
      sshKey: shared || undefined,
      credentials: shared ? undefined : ssh
        ? { sshPrivateKey: sshKey.trim() ? `${sshKey.trim()}\n` : undefined, passphrase: passphrase || undefined, knownHosts: knownHosts.trim() || undefined }
        : { username: username.trim() || undefined, token: token || undefined },
    }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['config-repository'] })
      void qc.invalidateQueries({ queryKey: ['repositories'] })
      toast(t('managed.connected'))
      onClose()
    },
  })

  return (
    <>
    <Dialog wide busy={connect.isPending} error={connect.error} onClose={onClose} onSubmit={() => connect.mutate()}
      title={t('managed.connectTitle')} submitLabel={t('managed.connectSubmit')}>
      <p className="muted">{t('managed.connectIntro')}</p>
      <label className="field">
        <span>{t('repos.url')}</span>
        <input value={url} onChange={(e) => setUrl(e.target.value)} required placeholder="https://gitlab.com/acme/proacd-config.git" spellCheck={false} autoCapitalize="none" />
        <small className="muted">{t('managed.urlHint')}</small>
      </label>
      <label className="field">
        <span>{t('managed.branch')}</span>
        <input value={branch} onChange={(e) => setBranch(e.target.value)} placeholder="main" spellCheck={false} autoCapitalize="none" />
      </label>
      {ssh && <SSHKeyField value={sharedKey} onChange={setSharedKey} onNew={() => setNewKey(true)} />}
      {shared ? null : ssh ? (
        <>
          <label className="field">
            <span>{t('repos.sshKey')}</span>
            <textarea className="mono" rows={5} value={sshKey} onChange={(e) => setSshKey(e.target.value)} required spellCheck={false} autoComplete="off" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" />
            <small className="muted">{t('managed.sshKeyHint')}</small>
          </label>
          <label className="field">
            <span>{t('repos.passphrase')}</span>
            <input type="password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} autoComplete="new-password" />
          </label>
          <label className="field">
            <span>{t('repos.knownHosts')}</span>
            <textarea className="mono" rows={3} value={knownHosts} onChange={(e) => setKnownHosts(e.target.value)} spellCheck={false} autoComplete="off" placeholder="git.example.com ssh-ed25519 AAAA…" />
            <small className="muted">{t('repos.knownHostsHint')}</small>
          </label>
        </>
      ) : (
        <div className="fields fields--2">
          <label className="field">
            <span>{t('managed.username')}</span>
            <input value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" spellCheck={false} autoCapitalize="none" />
          </label>
          <label className="field">
            <span>{t('managed.token')}</span>
            <input type="password" value={token} onChange={(e) => setToken(e.target.value)} required autoComplete="new-password" />
            <small className="muted">{t('managed.tokenHint')}</small>
          </label>
        </div>
      )}
    </Dialog>
    {newKey && <SSHKeyDialog onClose={() => setNewKey(false)} onCreated={(k) => setSharedKey(k.name)} />}
    </>
  )
}
