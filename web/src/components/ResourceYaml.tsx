import { useQuery } from '@tanstack/react-query'
import { lazy, Suspense, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import type { TreeNode } from '../types'
import { Icon } from './Icon'
import { ErrorBox, Loading } from './State'
import { useToast } from './Toast'

// The editor engine is big: it is fetched when the first YAML is opened.
const YamlView = lazy(() => import('./YamlView'))

/**
 * The YAML of one object of the application, as it is in the cluster, in a drawer on the right. The tree stays
 * in view and clickable: another YAML button swaps what the drawer shows. Esc closes it. The values of a Secret are hidden by the hub.
 */
export function ResourceYaml({ namespace, name, node, onClose }: { namespace: string; name: string; node: TreeNode; onClose: () => void }) {
  const { t } = useTranslation()
  const toast = useToast()
  const q = useQuery({
    queryKey: ['resource', namespace, name, node.group ?? '', node.kind, node.namespace ?? '', node.name],
    queryFn: () => api.resource(namespace, name, node),
    // Not reloaded by itself: that would move the text while someone reads it.
    refetchInterval: false,
    retry: false,
  })
  const copy = () => {
    if (q.data === undefined) return
    navigator.clipboard.writeText(q.data).then(() => toast(t('apps.yamlCopied')), () => toast(t('apps.yamlCopyFailed')))
  }

  useEffect(() => {
    // Esc closes the drawer, unless the editor used it first (to close its search box).
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape' && !e.defaultPrevented) onClose() }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  return (
    <aside className="drawer" aria-label={t('apps.yamlOf', { kind: node.kind, name: node.name })}>
      <header className="drawer__head">
        <div className="drawer__title">
          <span className="tree__kind">{node.kind}</span>
          <h2 className="mono">{node.name}</h2>
          {node.namespace && <span className="muted">{node.namespace}</span>}
        </div>
        {q.data !== undefined && (
          <button type="button" className="btn btn--small" onClick={copy}><Icon name="copy" size={14} /> {t('apps.copyYaml')}</button>
        )}
        <button type="button" className="btn btn--small" aria-label={t('common.close')} title={t('common.close')} onClick={onClose}><Icon name="x" size={14} /></button>
      </header>
      {node.kind === 'Secret' && <p className="muted yaml__note">{t('apps.secretHidden')}</p>}
      {q.isLoading && <Loading />}
      {q.error != null && <ErrorBox error={q.error} />}
      {q.data !== undefined && (
        <Suspense fallback={<Loading />}>
          <YamlView text={q.data} label={t('apps.yamlOf', { kind: node.kind, name: node.name })} />
        </Suspense>
      )}
    </aside>
  )
}
