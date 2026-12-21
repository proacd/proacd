import { useQuery } from '@tanstack/react-query'
import { useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../api'
import { ago, tone } from '../format'
import type { TreeNode } from '../types'
import { Icon } from './Icon'
import { ResourceYaml } from './ResourceYaml'
import { Loading } from './State'

const keyOf = (n: TreeNode) => `${n.group ?? ''}/${n.kind}/${n.namespace ?? ''}/${n.name}`

/** Whether this object or anything under it is not healthy. */
function troubled(n: TreeNode): boolean {
  return n.health !== 'Healthy' || (n.children ?? []).some(troubled)
}

function count(nodes: TreeNode[]): number {
  return nodes.reduce((sum, n) => sum + 1 + count(n.children ?? []), 0)
}

function withChildren(nodes: TreeNode[], into = new Set<string>()): Set<string> {
  for (const n of nodes) {
    if ((n.children ?? []).length > 0) into.add(keyOf(n))
    withChildren(n.children ?? [], into)
  }
  return into
}

/**
 * What the application runs, as a tree: the objects it manages, and under a workload what it created
 * (Deployment, ReplicaSet, Pods), each with its health. It is read live from the cluster; if that
 * cannot be done, `fallback` (the plain list) is shown with the reason.
 */
export function ResourceTree({ namespace, name, fallback }: { namespace: string; name: string; fallback: ReactNode }) {
  const { t, i18n } = useTranslation()
  const q = useQuery({
    queryKey: ['tree', namespace, name],
    queryFn: () => api.tree(namespace, name),
    refetchInterval: 10_000,
    retry: false,
  })
  // What the user closed; everything starts open, so a new Pod shows up without a click.
  const [closed, setClosed] = useState<Set<string>>(new Set())
  const [onlyProblems, setOnlyProblems] = useState(false)
  // The object whose YAML is open.
  const [viewing, setViewing] = useState<TreeNode>()
  const nodes = q.data
  const total = useMemo(() => (nodes ? count(nodes) : 0), [nodes])
  const bad = useMemo(() => (nodes ?? []).filter(troubled).length, [nodes])

  if (q.isLoading) return <Loading />
  if (q.isError || !nodes) {
    return (
      <>
        <p className="muted tree__note">{t('apps.treeUnavailable', { message: q.error instanceof Error ? q.error.message : '' })}</p>
        {fallback}
      </>
    )
  }

  const toggle = (k: string) => setClosed((c) => { const next = new Set(c); if (next.has(k)) next.delete(k); else next.add(k); return next })
  const rows: { node: TreeNode; depth: number }[] = []
  const walk = (list: TreeNode[], depth: number) => {
    for (const n of list) {
      if (onlyProblems && !troubled(n)) continue
      rows.push({ node: n, depth })
      if (!closed.has(keyOf(n))) walk(n.children ?? [], depth + 1)
    }
  }
  walk(nodes, 0)

  return (
    <div>
      <div className="tree__bar">
        <label className="check">
          <input type="checkbox" checked={onlyProblems} onChange={(e) => setOnlyProblems(e.target.checked)} />
          <span>{t('apps.onlyProblems')}{bad > 0 && <small className="muted"> ({bad})</small>}</span>
        </label>
        <span className="tree__tools">
          <button type="button" className="btn btn--small" onClick={() => setClosed(new Set())}>{t('apps.expandAll')}</button>
          <button type="button" className="btn btn--small" onClick={() => setClosed(withChildren(nodes))}>{t('apps.collapseAll')}</button>
          <span className="muted mono">{total}</span>
        </span>
      </div>
      {rows.length === 0 && <p className="muted tree__note">{t('apps.noProblems')}</p>}
      <ul className="tree" role="tree" aria-label={t('apps.resources')}>
        {rows.map(({ node: n, depth }) => {
          const k = keyOf(n)
          const kids = (n.children ?? []).length > 0
          const open = !closed.has(k)
          return (
            <li
              key={k} role="treeitem" aria-level={depth + 1} aria-expanded={kids ? open : undefined}
              className={`tree__row tree__row--${tone(n.health)}`} style={{ paddingLeft: `${0.6 + depth * 1.4}rem` }}
            >
              {kids ? (
                <button type="button" className="tree__twist" aria-label={`${open ? t('apps.collapse') : t('apps.expand')}: ${n.name}`} onClick={() => toggle(k)}>
                  <Icon name="chevron" size={14} className={open ? 'tree__chev is-open' : 'tree__chev'} />
                </button>
              ) : <span className="tree__twist" aria-hidden="true" />}
              <span className={`tree__dot tree__dot--${tone(n.health)}${n.health === 'Progressing' ? ' is-moving' : ''}`} title={t(`status.${n.health}`, { defaultValue: n.health })} role="img" aria-label={t(`status.${n.health}`, { defaultValue: n.health })} />
              <span className="tree__kind">{n.kind}</span>
              <span className="tree__name">{n.name}</span>
              {n.namespace && depth === 0 && <span className="muted tree__ns">{n.namespace}</span>}
              <span className="tree__info muted">{n.health === 'Missing' ? t('status.Missing') : n.info}</span>
              {n.health !== 'Missing' && (
                <button type="button" className="tree__yaml" title={t('apps.viewYaml', { kind: n.kind, name: n.name })} aria-label={t('apps.viewYaml', { kind: n.kind, name: n.name })} onClick={() => setViewing(n)}>
                  {t('apps.yaml')}
                </button>
              )}
              {n.createdAt && <span className="tree__age muted mono" title={n.createdAt}>{ago(n.createdAt, i18n.language)}</span>}
            </li>
          )
        })}
      </ul>
      {viewing && <ResourceYaml namespace={namespace} name={name} node={viewing} onClose={() => setViewing(undefined)} />}
    </div>
  )
}
