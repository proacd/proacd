import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { Dialog } from './Dialog'
import { Icon } from './Icon'
import { ErrorBox } from './State'
import { useToast } from './Toast'

const addressKey = 'proacd.hub.agents'

/** The command that installs the agent with kubectl: the whole manifest, piped into it. */
const apply = (manifest: string) => `kubectl apply -f - <<'EOF'\n${manifest}EOF`

/** How to install the agent of a cluster, and whether it has arrived. */
function Install({ name }: { name: string }) {
  const { t } = useTranslation()
  const toast = useToast()
  const [address, setAddress] = useState(() => localStorage.getItem(addressKey) ?? '')
  const [draft, setDraft] = useState<string>()
  const [tool, setTool] = useState<'helm' | 'kubectl'>('helm')
  const install = useQuery({
    queryKey: ['agent', name, address],
    queryFn: () => api.agentInstall(name, address),
    // The token of a new cluster takes a moment to be made.
    refetchInterval: (q) => (q.state.data && !q.state.data.ready && q.state.data.hubURL ? 1_000 : false),
    gcTime: 0,
  })
  const clusters = useQuery({ queryKey: ['clusters'], queryFn: api.clusters, refetchInterval: 3_000 })
  const connected = !!clusters.data?.find((c) => c.metadata.name === name)?.status?.connected
  const data = install.data
  const typed = draft ?? data?.hubURL ?? address
  const use = () => {
    const next = typed.trim()
    localStorage.setItem(addressKey, next)
    setAddress(next)
  }
  const command = data?.manifest ? (tool === 'helm' && data.helm ? data.helm : apply(data.manifest)) : ''
  const copy = () => {
    void navigator.clipboard?.writeText(command).then(() => toast(t('clusters.copied')))
  }

  return (
    <>
      <label className="field">
        <span>{t('clusters.hubAddress')}</span>
        <span className="addr">
          <input value={typed} placeholder="https://agents.example.com" onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); use() } }} />
          <button type="button" className="btn" onClick={use} disabled={!typed.trim()}>{t('clusters.useAddress')}</button>
        </span>
        <small className="muted">{t('clusters.hubAddressHint')}</small>
      </label>
      {typed.startsWith('http://') && <p className="notice">{t('clusters.plainHTTP')}</p>}
      {install.isError && <ErrorBox error={install.error} />}
      {data && !data.ready && data.hubURL && <p className="muted" role="status">{t('clusters.preparing')}</p>}
      {data?.manifest && (
        <>
          <div className="tabs" role="group" aria-label={t('clusters.tool')}>
            {(['helm', 'kubectl'] as const).map((x) => (
              <button key={x} type="button" className="tab" aria-pressed={tool === x} onClick={() => setTool(x)}>{x === 'helm' ? 'Helm' : 'kubectl'}</button>
            ))}
          </div>
          <p>{t('clusters.run')}</p>
          <div className="install">
            {/* The token stays off the screen; the copy carries it. */}
            <pre className="install__code">{data.token ? command.replace(data.token, '••••••••') : command}</pre>
            <button type="button" className="btn btn--primary install__copy" onClick={copy}>
              <Icon name="copy" size={14} />{t('clusters.copy')}
            </button>
          </div>
          <small className="muted">{t('clusters.installNote')}</small>
        </>
      )}
      <p className={`beacon ${connected ? 'beacon--on' : 'beacon--off'}`} role="status">
        <span className="beacon__dot" aria-hidden="true" />
        {t(connected ? 'clusters.connected' : 'clusters.waitingAgent')}
      </p>
    </>
  )
}

/** Registers a cluster and then shows how to join it. With `existing`, only the second part. */
export function AddClusterDialog({ existing, onClose }: { existing?: string; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [name, setName] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [made, setMade] = useState(existing)
  const create = useMutation({
    mutationFn: () => api.createCluster(name.trim(), displayName.trim()),
    onSuccess: () => { setMade(name.trim()); void qc.invalidateQueries({ queryKey: ['clusters'] }) },
  })

  if (made) {
    return (
      <Dialog key="install" wide title={t('clusters.installTitle', { name: made })} onClose={onClose}>
        <Install name={made} />
      </Dialog>
    )
  }
  return (
    <Dialog key="name" title={t('clusters.add')} onClose={onClose} onSubmit={() => create.mutate()}
      submitLabel={t('clusters.create')} busy={create.isPending} error={create.error}>
      <label className="field">
        <span>{t('clusters.name')}</span>
        <input required pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?" maxLength={63} placeholder="eu-west" value={name} onChange={(e) => setName(e.target.value)} />
        <small className="muted">{t('clusters.nameHint')}</small>
      </label>
      <label className="field">
        <span>{t('clusters.displayName')}</span>
        <input value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
      </label>
    </Dialog>
  )
}
