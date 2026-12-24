import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { AddClusterDialog } from '../components/AddClusterDialog'
import { Icon } from '../components/Icon'
import { Dialog } from '../components/Dialog'
import { Page } from '../components/Page'
import { Empty, ErrorBox, Loading } from '../components/State'
import { useToast } from '../components/Toast'
import { ago } from '../format'
import type { AddonStatus, Cluster } from '../types'

/** Whether the External Secrets Operator is in the cluster, and who put it there. */
function SecretsState({ status }: { status?: AddonStatus }) {
  const { t } = useTranslation()
  if (!status || status.state === 'Unknown') return <span className="muted">{t('clusters.secretsUnknown')}</span>
  if (status.state === 'NotInstalled') return <span className="muted">{t('clusters.secretsOff')}</span>
  const by = status.managedBy === 'ProaCD' ? t('clusters.secretsByProaCD') : t('clusters.secretsByOthers')
  return <span title={by}>{[status.version, by].filter(Boolean).join(' · ')}</span>
}

/** Has the hub install External Secrets in a cluster, or stop keeping it. Only the hub's administrators see it. */
function SecretsAction({ cluster }: { cluster: Cluster }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const toast = useToast()
  const [asking, setAsking] = useState(false)
  const status = cluster.addons?.externalSecrets
  const name = cluster.metadata.name
  const enable = status?.state === 'NotInstalled'
  const done = (message: string) => { void qc.invalidateQueries({ queryKey: ['clusters'] }); toast(message); setAsking(false) }
  const run = useMutation({
    mutationFn: async () => { await (enable ? api.enableSecrets(name) : api.disableSecrets(name)) },
    onSuccess: () => done(t(enable ? 'clusters.secretsEnabled' : 'clusters.secretsStopped')),
  })
  const keeps = status?.state === 'Installed' && status.managedBy === 'ProaCD'
  if (!enable && !keeps) return null
  return (
    <>
      <button type="button" className="btn btn--small" onClick={() => setAsking(true)}>
        {t(enable ? 'clusters.secretsEnable' : 'clusters.secretsStop')}
      </button>
      {asking && (
        <Dialog
          title={t(enable ? 'clusters.secretsEnableTitle' : 'clusters.secretsStopTitle', { name })} onClose={() => setAsking(false)}
          onSubmit={() => run.mutate()} submitLabel={t(enable ? 'clusters.secretsEnable' : 'clusters.secretsStop')} busy={run.isPending} error={run.error}
        >
          <p className="muted">{t(enable ? 'clusters.secretsEnableText' : 'clusters.secretsStopText')}</p>
        </Dialog>
      )}
    </>
  )
}

export function Clusters() {
  const { t, i18n } = useTranslation()
  const q = useQuery({ queryKey: ['clusters'], queryFn: api.clusters })
  const apps = useQuery({ queryKey: ['applications'], queryFn: api.applications })
  const me = useQuery({ queryKey: ['me'], queryFn: api.me })
  // true adds a cluster; a name shows again how to install the agent of that one.
  const [joining, setJoining] = useState<string | true>()
  const perCluster = new Map<string, number>()
  for (const a of apps.data ?? []) {
    perCluster.set(a.spec.destination.cluster, (perCluster.get(a.spec.destination.cluster) ?? 0) + 1)
  }

  return (
    <Page
      eyebrow={t('nav.fleet')} title={t('clusters.title')}
      actions={me.data?.admin && (
        <button type="button" className="btn btn--primary" onClick={() => setJoining(true)}>
          <Icon name="plus" size={16} />{t('clusters.add')}
        </button>
      )}
    >
      {joining && <AddClusterDialog existing={joining === true ? undefined : joining} onClose={() => setJoining(undefined)} />}
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {q.data?.length === 0 && (
        <div className="panel"><Empty title={t('clusters.noneYet')}>{t('clusters.noneYetHint')}</Empty></div>
      )}
      <div className="cards">
        {q.data?.map((c) => {
          const on = !!c.status?.connected
          return (
            <article key={`${c.metadata.namespace}/${c.metadata.name}`} className="panel cluster">
              <div className="cluster__top">
                <div>
                  <h2 className="cluster__name">{c.spec.displayName ?? c.metadata.name}</h2>
                  <div className="cluster__id">{c.metadata.name}</div>
                </div>
                <span className={`beacon ${on ? 'beacon--on' : 'beacon--off'}`}>
                  <span className="beacon__dot" aria-hidden="true" />
                  {t(on ? 'clusters.connected' : 'clusters.disconnected')}
                </span>
              </div>
              <dl className="facts">
                <div className="fact"><dt>{t('clusters.kubernetes')}</dt><dd>{c.status?.kubernetesVersion ?? '–'}</dd></div>
                <div className="fact"><dt>{t('clusters.agent')}</dt><dd>{c.status?.agentVersion ?? '–'}</dd></div>
                <div className="fact"><dt>{t('clusters.lastSeen')}</dt><dd>{ago(c.status?.lastHeartbeat, i18n.language)}</dd></div>
                <div className="fact"><dt>{t('nav.applications')}</dt><dd>{perCluster.get(c.metadata.name) ?? 0}</dd></div>
                <div className="fact"><dt>{t('clusters.secrets')}</dt><dd><SecretsState status={c.addons?.externalSecrets} /></dd></div>
              </dl>
              {me.data?.admin && (
                <div className="cluster__actions">
                  {!on && <button type="button" className="btn btn--small" onClick={() => setJoining(c.metadata.name)}>{t('clusters.install')}</button>}
                  <SecretsAction cluster={c} />
                </div>
              )}
            </article>
          )
        })}
      </div>
    </Page>
  )
}
