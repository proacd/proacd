import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { SSHKey } from '../types'
import { Dialog } from './Dialog'
import { Icon } from './Icon'
import { useToast } from './Toast'

interface Props {
  /** The key being changed; without it the dialog saves a new one. */
  sshKey?: SSHKey
  /** Told the key that was just saved, by a form that opened this dialog to have one more to choose. */
  onCreated?: (created: SSHKey) => void
  onClose: () => void
}

/** Saves a private SSH key that repositories can share, or replaces it. The private key is never shown back. */
export function SSHKeyDialog({ sshKey, onCreated, onClose }: Props) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const [name, setName] = useState(sshKey?.name ?? '')
  const [privateKey, setPrivateKey] = useState('')
  const [passphrase, setPassphrase] = useState('')
  const [knownHosts, setKnownHosts] = useState('')
  const [removing, setRemoving] = useState(false)
  const done = (message: string) => {
    void qc.invalidateQueries({ queryKey: ['ssh-keys'] })
    toast(message)
    onClose()
  }
  const save = useMutation({
    mutationFn: () => {
      const body = {
        privateKey: privateKey.trim() ? `${privateKey.trim()}\n` : undefined,
        passphrase: passphrase || undefined, knownHosts: knownHosts.trim() || undefined,
      }
      return sshKey ? api.updateSSHKey(sshKey.name, body) : api.createSSHKey({ ...body, name: name.trim() })
    },
    onSuccess: (saved) => {
      if (!sshKey) {
        qc.setQueryData<SSHKey[]>(['ssh-keys'], (old) => old && [...old, saved])
        onCreated?.(saved)
      }
      done(t('sshKeys.saved', { name: saved.name }))
    },
  })
  const remove = useMutation({ mutationFn: () => api.deleteSSHKey(sshKey!.name), onSuccess: () => done(t('sshKeys.deleted', { name: sshKey!.name })) })

  if (removing) {
    return (
      <Dialog key="remove" title={t('sshKeys.delete')} onClose={() => setRemoving(false)} onSubmit={() => remove.mutate()}
        submitLabel={t('sshKeys.delete')} danger busy={remove.isPending} error={remove.error}>
        <p>{t('sshKeys.deleteText', { name: sshKey!.name })}</p>
      </Dialog>
    )
  }
  return (
    <Dialog key="form" wide title={sshKey ? t('sshKeys.editTitle', { name: sshKey.name }) : t('sshKeys.new')} onClose={onClose}
      onSubmit={() => save.mutate()} busy={save.isPending} error={save.error}
      extra={sshKey && <button type="button" className="btn btn--small" onClick={() => setRemoving(true)}><Icon name="trash" size={14} />{t('sshKeys.delete')}</button>}>
      {!sshKey && (
        <label className="field">
          <span>{t('sshKeys.name')}</span>
          <input required pattern="[a-z0-9]([\-a-z0-9]*[a-z0-9])?" maxLength={50} placeholder="gitlab" value={name} onChange={(e) => setName(e.target.value)} autoCapitalize="none" spellCheck={false} />
        </label>
      )}
      <label className="field">
        <span>{t('repos.sshKey')}</span>
        <textarea className="mono" rows={5} required={!sshKey} value={privateKey} onChange={(e) => setPrivateKey(e.target.value)} spellCheck={false} autoComplete="off" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" />
        <small className="muted">{sshKey ? t('sshKeys.keyKept') : t('sshKeys.keyHint')}</small>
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
    </Dialog>
  )
}
