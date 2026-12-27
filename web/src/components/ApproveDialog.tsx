import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { nextVersions } from '../versions'
import { shortRevision } from '../format'
import { around, lineDiff } from '../lineDiff'
import type { Pipeline, StageChanges, StageStatus } from '../types'
import { Dialog } from './Dialog'
import { Icon } from './Icon'
import { ErrorBox, Loading } from './State'

export interface Pending {
  pipeline: Pipeline
  stage: string
  status: StageStatus
  /** Given with the approval, for a tag whose commit the image does not say. */
  commit?: string
  /** The name of the Git tag to create. */
  tag?: string
}

/** Says what an approval changes, before it is given: the version first, then the files line by line. */
export function ApproveDialog({ pending, busy, error, onCancel, onConfirm }: {
  pending: Pending
  busy: boolean
  error: unknown
  onCancel: () => void
  /** The tag and the commit are given only when the stage creates a tag. */
  onConfirm: (commit?: string, tag?: string) => void
}) {
  const { t } = useTranslation()
  const { namespace, name } = pending.pipeline.metadata
  const q = useQuery({ queryKey: ['stage-changes', namespace, name, pending.stage, pending.status.proposal], queryFn: () => api.stageChanges(namespace, name, pending.stage), refetchInterval: false })
  const tagged = Boolean(pending.pipeline.spec.stages.find((s) => s.name === pending.stage)?.createTag)
  const release = useQuery({ queryKey: ['stage-release', namespace, name, pending.stage, pending.status.proposal], queryFn: () => api.release(namespace, name, pending.stage), enabled: tagged, refetchInterval: false, retry: false })
  const [typedCommit, setCommit] = useState<string>()
  const [typedTag, setTag] = useState<string>()
  const commit = typedCommit ?? release.data?.suggestedCommit ?? ''
  const next = nextVersions(release.data?.latest)
  // An image named after a version names the tag too; for one named after its commit, the next version is offered.
  const tag = typedTag ?? (/^v?\d+\.\d+/.test(release.data?.tag ?? '') ? release.data!.tag : (next[0]?.tag ?? ''))
  // What is shown must be what is approved.
  const stale = Boolean(q.data && q.data.proposal !== pending.status.proposal)

  return (
    <Dialog wide title={t('approve.title', { app: name, stage: pending.stage })} onClose={onCancel} busy={busy || q.isLoading || stale || (tagged && !release.data)} error={error}
      onSubmit={() => onConfirm(release.data && !release.data.commit ? commit.trim() || undefined : undefined, tag.trim() || undefined)} submitLabel={t('approve.submit', { stage: pending.stage })}>
      {q.isLoading && <Loading />}
      {q.isError && <ErrorBox error={q.error} onRetry={() => void q.refetch()} />}
      {stale && <div className="alert alert--warn" role="alert"><p>{t('approve.stale')}</p></div>}
      {q.data && <Changes changes={q.data} />}
      {release.isError && <ErrorBox error={release.error} onRetry={() => void release.refetch()} />}
      {release.data && (
        <label className="field">
          <span>{t('approve.tagName')}</span>
          <input value={tag} onChange={(e) => setTag(e.target.value)} required placeholder="v1.0.0" spellCheck={false} autoCapitalize="none" />
          <small className="muted">{t('approve.tagHint', { repository: release.data.repository })}{release.data.commit && <span className="mono"> ({shortRevision(release.data.commit)})</span>}</small>
        </label>
      )}
      {next.length > 0 && (
        <div className="field">
          <span className="muted">{t('approve.latest', { tag: release.data!.latest })}</span>
          <div className="tabs" role="group" aria-label={t('approve.nextVersion')}>
            {next.map((n) => (
              <button key={n.kind} type="button" className="tab" aria-pressed={tag === n.tag} onClick={() => setTag(n.tag)}>{t(`approve.${n.kind}`)} · {n.tag}</button>
            ))}
          </div>
        </div>
      )}
      {release.data && !release.data.commit && (
        <label className="field">
          <span>{t('approve.commit')}</span>
          <input value={commit} onChange={(e) => setCommit(e.target.value)} required pattern="[0-9a-fA-F]{7,40}" spellCheck={false} />
          <small className="muted">{t('approve.commitHint')}</small>
        </label>
      )}
    </Dialog>
  )
}

function Changes({ changes: c }: { changes: StageChanges }) {
  const { t } = useTranslation()
  const templates = c.current.templates !== c.next.templates
  return (
    <>
      <p className="muted">{t('approve.text', { from: c.from, to: c.to })}</p>
      <div className="move">
        <div className="move__side">
          <span className="move__label">{t('approve.now', { stage: c.to })}</span>
          <strong className="mono">{c.current.image ?? '–'}</strong>
        </div>
        <Icon name="arrow" size={20} />
        <div className="move__side move__side--next">
          <span className="move__label">{t('approve.after', { stage: c.to })}</span>
          <strong className="mono">{c.next.image ?? '–'}</strong>
        </div>
      </div>
      <p>{templates
        ? t('approve.templatesChange', { from: shortRevision(c.current.templates) || '–', to: shortRevision(c.next.templates) || '–' })
        : t('approve.templatesSame')}</p>
      {c.warning && <div className="alert alert--warn"><p>{t('approve.warning', { error: c.warning })}</p></div>}
      {c.files.length > 0 && (
        <div className="diffs">
          <strong>{t('approve.files', { count: c.files.length })}</strong>
          {c.files.map((f) => (
            <details key={f.path} open={c.files.length < 4}>
              <summary className="mono">{f.path}</summary>
              <pre className="lines">
                {around(lineDiff(f.before, f.after)).map((l, i) => (
                  <span key={i} className={`lines__${l.kind}`}>{l.kind === 'add' ? '+ ' : l.kind === 'del' ? '- ' : '  '}{l.text}{'\n'}</span>
                ))}
              </pre>
            </details>
          ))}
        </div>
      )}
    </>
  )
}
