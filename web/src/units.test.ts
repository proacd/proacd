import { describe, expect, it } from 'vitest'
import type { Application, Pipeline } from './types'
import { buildUnits } from './units'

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
