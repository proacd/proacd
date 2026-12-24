import { describe, expect, it } from 'vitest'
import type { Application, Pipeline } from './types'
import { buildUnits, imageVersion, activity, withApprovals } from './units'

const managed = (name: string, environment: string) =>
  ({ metadata: { namespace: 'proj-shop', name }, spec: { project: 'shop', environment,
    source: { repository: 'code', path: 'proacd', values: { repository: 'config', path: 'projects/shop/apps/api', files: [] } } } }) as unknown as Application

const app = (name: string, environment: string, repository: string, path: string) =>
  ({ metadata: { namespace: 'proj-shop', name }, spec: { project: 'shop', environment, source: { repository, path } } }) as unknown as Application

describe('buildUnits', () => {
  it('shows a managed application once, with its environments in order', () => {
    const units = buildUnits([managed('api-prod', 'shop-prod'), managed('api-dev', 'shop-dev')], [], 'config')
    expect(units.map((u) => [u.name, u.apps.map((a) => a.metadata.name)])).toEqual([['api', ['api-dev', 'api-prod']]])
  })

  it('keeps applications of manifests on their own, one by one', () => {
    const units = buildUnits([app('web-prod', 'shop-prod', 'r', 'web/prod'), app('web', 'shop-dev', 'r', 'web/dev')], [], 'config')
    expect(units.map((u) => [u.name, u.apps.length, u.pipeline])).toEqual([['web-prod', 1, undefined], ['web', 1, undefined]])
  })

  it('attaches the pipeline of a managed application to it', () => {
    const pipeline = { metadata: { name: 'api' }, spec: { project: 'shop', repository: 'config', stages: [
      { name: 'dev', environment: 'shop-dev', path: 'projects/shop/apps/api/shop-dev/release.yaml' }] } } as unknown as Pipeline
    expect(buildUnits([managed('api-dev', 'shop-dev')], [pipeline], 'config')[0].pipeline).toBe(pipeline)
  })
})

describe('imageVersion', () => {
  it('reads the tag or the digest, also from a registry with a port', () => {
    expect(imageVersion('registry.local:5000/acme/web:1.4.0')).toEqual({ name: 'web', version: '1.4.0' })
    expect(imageVersion('ghcr.io/acme/web@sha256:0123456789abcdef')).toEqual({ name: 'web', version: 'sha256:0123456' })
    expect(imageVersion('localhost:5000/nginx')).toEqual({ name: 'nginx', version: 'latest' })
  })
})

describe('activity', () => {
  const app = (status: object, automated = true) => ({ spec: { syncPolicy: automated ? { automated: {} } : {} }, status }) as never
  it('says when something is on its way to the cluster', () => {
    expect(activity(app({}))).toBe('loading')
    expect(activity(app({ syncStatus: 'Synced', healthStatus: 'Progressing' }))).toBe('syncing')
    expect(activity(app({ syncStatus: 'OutOfSync', revision: 'a', sourceRevision: 'b' }))).toBe('syncing')
    expect(activity(app({ syncStatus: 'OutOfSync', revision: 'a', sourceRevision: 'b' }, false))).toBeUndefined()
    expect(activity(app({ healthStatus: 'Progressing', conditions: [{ type: 'Ready', status: 'False' }] }))).toBeUndefined()
  })
})

describe('withApprovals', () => {
  it('says an approval was given while the hub has not acted on it', () => {
    const pipeline = (annotation: string) => ({
      metadata: { name: 'web', namespace: 'p', annotations: { 'approve.gitops.proacd.io/prod': annotation } },
      spec: { project: 'p', stages: [] },
      status: { stages: [{ name: 'prod', phase: 'WaitingApproval', proposal: 'abc' }] },
    })
    expect(withApprovals(pipeline('abc')).status?.stages?.[0].phase).toBe('Approved')
    // An approval of an older change does not count for this one.
    expect(withApprovals(pipeline('old')).status?.stages?.[0].phase).toBe('WaitingApproval')
  })
})
