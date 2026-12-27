import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import { MemoryRouter } from 'react-router-dom'
import i18n from 'i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import { Pipelines } from './Pipelines'
import type { Pipeline } from '../types'

const pipeline: Pipeline = {
  metadata: { name: 'shop', namespace: 'default' },
  spec: {
    project: 'shop',
    stages: [
      { name: 'dev', environment: 'dev' },
      { name: 'prod', environment: 'prod', approval: { required: true } },
    ],
  },
  status: {
    stages: [
      { name: 'dev', phase: 'Healthy', revision: 'main' },
      { name: 'prod', phase: 'WaitingApproval', proposal: 'abc123def456', message: '1 file(s) differ' },
    ],
  },
}

const scheduled: Pipeline = {
  metadata: { name: 'shop', namespace: 'default' },
  spec: {
    project: 'shop',
    stages: [
      { name: 'dev', environment: 'dev' },
      { name: 'prod', environment: 'prod', promoteAfter: '72h0m0s' },
    ],
  },
  status: {
    stages: [
      { name: 'dev', phase: 'Healthy', revision: 'main' },
      { name: 'prod', phase: 'Scheduled', proposal: 'abc123def456', promoteAt: new Date(Date.now() + 50 * 3600_000).toISOString(), message: 'long text' },
    ],
  },
}

let current: Pipeline[] = [pipeline]
let running: Record<string, string> = {}
const approve = vi.fn().mockResolvedValue(undefined)
const promoteNow = vi.fn().mockResolvedValue(undefined)
const pausePipeline = vi.fn().mockResolvedValue(undefined)
vi.mock('../api', () => ({
  api: {
    pipelines: () => Promise.resolve(current),
    applications: () => Promise.resolve(Object.entries(running).map(([environment, tag]) => ({
      metadata: { name: environment, namespace: 'default' },
      spec: { project: 'shop', environment, source: { values: { path: 'apps/web' } } },
      status: { images: [`ghcr.io/acme/web:${tag}`] },
    }))),
    me: () => Promise.resolve({ admin: false, identity: { subject: 'rita' }, projects: [{ namespace: 'proacd-system', name: 'shop', permissions: ['promote'] }] }),
    approve: (...a: unknown[]) => approve(...a),
    stageChanges: () => Promise.resolve({ from: 'dev', to: 'prod', proposal: 'abc123def456', current: { image: '1.0.0' }, next: { image: '1.1.0' }, files: [] }),
    promoteNow: (...a: unknown[]) => promoteNow(...a),
    pausePipeline: (...a: unknown[]) => pausePipeline(...a),
  },
}))

async function setup(lang: string) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: lang, fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <MemoryRouter><QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <Pipelines />
      </QueryClientProvider></MemoryRouter>
    </I18nextProvider>,
  )
}

describe('Pipelines', () => {
  beforeEach(() => {
    current = [pipeline]
    vi.clearAllMocks()
  })

  it('counts down to a scheduled promotion and promotes the change that is shown now', async () => {
    current = [scheduled]
    await setup('en')
    expect(await screen.findByText('Scheduled')).toBeInTheDocument()
    expect(screen.getByText(/Promotes in 2d 1h|Promotes in 2d 2h/)).toBeInTheDocument()
    expect(screen.queryByText('long text')).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Promote now' }))
    await waitFor(() => expect(promoteNow).toHaveBeenCalledWith('default', 'shop', 'prod', 'abc123def456'))
  })

  it('pauses and resumes a pipeline', async () => {
    current = [scheduled]
    await setup('en')
    await userEvent.click(await screen.findByRole('button', { name: 'Pause: shop' }))
    await waitFor(() => expect(pausePipeline).toHaveBeenCalledWith('default', 'shop', true))
  })

  it('does not offer to skip the wait while the pipeline is paused', async () => {
    current = [{ ...scheduled, spec: { ...scheduled.spec, paused: true } }]
    await setup('en')
    expect(await screen.findByText('Paused')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Promote now' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Resume: shop' })).toBeInTheDocument()
  })

  it('shows the stages and approves exactly the proposal that is shown', async () => {
    await setup('en')
    expect(await screen.findByText('Waiting for approval')).toBeInTheDocument()
    expect(screen.getByText('Healthy')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Approve' }))
    // What changes is said before the approval is given.
    expect(await screen.findByText('1.1.0')).toBeInTheDocument()
    expect(screen.getByRole('dialog')).toHaveTextContent('1.0.0')
    expect(approve).not.toHaveBeenCalled()

    await userEvent.click(screen.getByRole('button', { name: 'Approve and send to prod' }))
    await waitFor(() => expect(approve).toHaveBeenCalledWith('default', 'shop', 'prod', 'abc123def456', undefined, undefined))
  })

  it('can be cancelled without approving', async () => {
    await setup('en')
    await userEvent.click(await screen.findByRole('button', { name: 'Approve' }))
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(approve).not.toHaveBeenCalled()
  })

  it('is translated', async () => {
    await setup('pt-BR')
    expect(await screen.findByText('Aguardando aprovação')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Aprovar' })).toBeInTheDocument()
  })
})

describe('Pipelines in order', () => {
  const healthy: Pipeline = {
    ...pipeline,
    spec: { ...pipeline.spec, stages: pipeline.spec.stages.map((s) => ({ ...s, path: `apps/web/${s.name}/release.yaml` })) },
    status: { stages: [{ name: 'dev', phase: 'Healthy' }, { name: 'prod', phase: 'Healthy' }] },
  }

  it('shows them in short until the details are asked for', async () => {
    current = [healthy]
    running = { dev: '1.0.0', prod: '1.0.0' }
    await setup('en')
    await userEvent.click(await screen.findByRole('button', { name: 'Show details' }))
    expect(screen.getByRole('button', { name: 'Hide details' })).toBeInTheDocument()
    expect(screen.getAllByText('Needs approval').length).toBeGreaterThan(1)
  })

  it('does not take different versions as in order, however healthy', async () => {
    current = [healthy]
    running = { dev: '1.1.0', prod: '1.0.0' }
    await setup('en')
    expect(await screen.findByText('Different versions')).toBeInTheDocument()
    // The boat waits where the new version got to.
    expect(screen.getAllByText(/is here$/)).toHaveLength(1)
    expect(screen.getByText('Version 1.1.0 is here')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Show details' })).not.toBeInTheDocument()
  })
})
