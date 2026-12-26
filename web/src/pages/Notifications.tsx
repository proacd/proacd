import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { ChipsInput } from '../components/ChipsInput'
import { Dialog } from '../components/Dialog'
import { Icon } from '../components/Icon'
import { Page } from '../components/Page'
import { SelectInput } from '../components/SelectInput'
import { Empty, ErrorBox, Loading } from '../components/State'
import { useToast } from '../components/Toast'
import { ago } from '../format'
import type { Channel, ChannelType } from '../types'

const kinds: { value: ChannelType; label: string }[] = [
  { value: 'slack', label: 'Slack' },
  { value: 'telegram', label: 'Telegram' },
  { value: 'email', label: 'Email (Resend)' },
]
const languages = [{ value: 'en', label: 'English' }, { value: 'pt-BR', label: 'Português (Brasil)' }, { value: 'es', label: 'Español' }]

function ChannelDialog({ channel, onClose }: { channel?: Channel; onClose: () => void }) {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects })
  const [name, setName] = useState(channel?.name ?? '')
  const [type, setType] = useState<ChannelType>(channel?.type ?? 'slack')
  const [language, setLanguage] = useState(channel?.language ?? (languages.some((l) => l.value === i18n.language) ? i18n.language : 'en'))
  const [token, setToken] = useState('')
  const [chatID, setChatID] = useState(channel?.chatID ?? '')
  const [from, setFrom] = useState(channel?.from ?? '')
  const [to, setTo] = useState(channel?.to ?? [])
  const [allowed, setAllowed] = useState(channel?.projects ?? [])
  const [clusterAlerts, setClusterAlerts] = useState(channel?.clusterAlerts ?? false)
  const [removing, setRemoving] = useState(false)
  // The token of one service means nothing to another.
  const needsToken = !channel || type !== channel.type
  const done = () => { void qc.invalidateQueries({ queryKey: ['channels'] }); onClose() }
  const save = useMutation({
    mutationFn: () => {
      const body = { type, language, projects: allowed, clusterAlerts, chatID: chatID.trim() || undefined, from: from.trim() || undefined, to, token: token.trim() || undefined }
      return channel ? api.updateChannel(channel.name, body) : api.createChannel({ ...body, name: name.trim() })
    },
    onSuccess: done,
  })
  const remove = useMutation({ mutationFn: () => api.deleteChannel(channel!.name), onSuccess: done })

  if (removing) {
    return (
      <Dialog key="remove" title={t('notify.delete')} onClose={() => setRemoving(false)} onSubmit={() => remove.mutate()}
        submitLabel={t('notify.delete')} danger busy={remove.isPending} error={remove.error}>
        <p>{t('notify.deleteText', { name: channel!.name })}</p>
      </Dialog>
    )
  }
  return (
    <Dialog key="form" title={channel ? t('notify.editTitle', { name: channel.name }) : t('notify.new')} onClose={onClose}
      onSubmit={() => save.mutate()} busy={save.isPending} error={save.error}
      extra={channel && <button type="button" className="btn btn--small" onClick={() => setRemoving(true)}><Icon name="trash" size={14} />{t('notify.delete')}</button>}>
      {!channel && (
        <label className="field">
          <span>{t('notify.name')}</span>
          <input required pattern="[a-z0-9]([a-z0-9\\-]*[a-z0-9])?" maxLength={40} placeholder="team-slack" value={name} onChange={(e) => setName(e.target.value)} />
        </label>
      )}
      <div className="fields fields--2">
        <div className="field">
          <span>{t('notify.type')}</span>
          <SelectInput label={t('notify.type')} value={type} onChange={(v) => setType(v as ChannelType)} options={kinds} />
        </div>
        <div className="field">
          <span>{t('notify.language')}</span>
          <SelectInput label={t('notify.language')} value={language} onChange={setLanguage} options={languages} />
        </div>
      </div>
      <label className="field">
        <span>{t(`notify.token.${type}`)}</span>
        <input type="password" required={needsToken} value={token} onChange={(e) => setToken(e.target.value)} autoComplete="new-password"
          placeholder={needsToken ? '' : t('notify.tokenKept')} />
        <small className="muted">{t(`notify.tokenHint.${type}`)}</small>
      </label>
      {type === 'telegram' && (
        <label className="field">
          <span>{t('notify.chat')}</span>
          <input required value={chatID} onChange={(e) => setChatID(e.target.value)} placeholder="-1001234567890" spellCheck={false} />
          <small className="muted">{t('notify.chatHint')}</small>
        </label>
      )}
      {type === 'email' && (<>
        <label className="field">
          <span>{t('notify.from')}</span>
          <input required value={from} onChange={(e) => setFrom(e.target.value)} placeholder="ProaCD <proacd@acme.dev>" spellCheck={false} />
          <small className="muted">{t('notify.fromHint')}</small>
        </label>
        <div className="field">
          <span>{t('notify.to')}</span>
          <ChipsInput value={to} onChange={setTo} label={t('notify.to')} placeholder="team@acme.dev" />
        </div>
      </>)}
      <div className="field">
        <span>{t('notify.projects')}</span>
        <ChipsInput value={allowed} onChange={setAllowed} label={t('notify.projects')} creatable={false}
          suggestions={(projects.data ?? []).map((p) => p.metadata.name)} />
        <small className="muted">{t('notify.projectsHint')}</small>
      </div>
      <label className="check"><input type="checkbox" checked={clusterAlerts} onChange={(e) => setClusterAlerts(e.target.checked)} /><span>{t('notify.clusterAlerts')}</span></label>
    </Dialog>
  )
}

export function Notifications() {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const q = useQuery({ queryKey: ['channels'], queryFn: api.channels })
  const [editing, setEditing] = useState<Channel | 'new' | null>(null)
  const test = useMutation({
    mutationFn: (name: string) => api.testChannel(name),
    onSuccess: () => toast(t('notify.testSent')),
    onSettled: () => void qc.invalidateQueries({ queryKey: ['channels'] }),
  })

  return (
    <Page
      eyebrow={t('nav.access')} title={t('notify.title')}
      actions={<button className="btn btn--primary" onClick={() => setEditing('new')}><Icon name="plus" size={16} />{t('notify.new')}</button>}
    >
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {test.isError && <ErrorBox error={test.error} />}
      {q.data?.length === 0 && <div className="panel"><Empty title={t('notify.noneYet')}>{t('notify.noneYetHint')}</Empty></div>}
      <div className="cards cards--wide">
        {(q.data ?? []).map((c) => (
          <article key={c.name} className="panel cluster">
            <div className="cluster__top">
              <div className="repo__id">
                <h2 className="cluster__name">{c.name}</h2>
                <div className="cluster__id mono">{kinds.find((k) => k.value === c.type)?.label}</div>
              </div>
            </div>
            {c.lastError && <p className="repo__error" role="status">{c.lastError}</p>}
            <dl className="facts">
              <div className="fact"><dt>{t('notify.projects')}</dt><dd>{c.projects.join(', ') || t('notify.noProject')}</dd></div>
              <div className="fact"><dt>{t('notify.lastSent')}</dt><dd>{c.lastSentAt ? ago(c.lastSentAt, i18n.language) : '–'}</dd></div>
            </dl>
            <div className="repo__actions">
              <button className="btn btn--small" disabled={test.isPending} onClick={() => test.mutate(c.name)}><Icon name="arrow" size={14} />{t('notify.test')}</button>
              <button className="btn btn--small" onClick={() => setEditing(c)}><Icon name="edit" size={14} />{t('common.edit')}</button>
            </div>
          </article>
        ))}
      </div>
      {editing && <ChannelDialog channel={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
    </Page>
  )
}
