import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { Pipeline, Project } from '../types'
import { ToastProvider } from '../components/Toast'
import { PipelineForm } from './PipelineEditor'

const createPipeline = vi.fn()
const updatePipeline = vi.fn()
const config = { connected: true, name: 'proacd-config' }

const project: Project = {
  metadata: { namespace: 'default', name: 'shop' },
  spec: { sourceRepositories: ['shop-config'], destinations: [{ cluster: '*' }], roles: [{ name: 'release', groups: ['shop-release'], permissions: ['approve'] }] },
} as Project

vi.mock('../api', () => ({
  api: {
    me: () => Promise.resolve({ identity: { subject: 'a' }, admin: false, projects: [{ namespace: 'default', name: 'shop', permissions: ['admin'] }] }),
    projects: () => Promise.resolve([project]),
    configRepository: () => Promise.resolve(config),
    applications: () => Promise.resolve(['prod', 'stg', 'dev'].map((n) => ({ metadata: { name: `api-shop-${n}` }, spec: { project: 'shop', environment: `shop-${n}`, source: { repository: 'code', path: 'proacd', values: { repository: 'proacd-config', path: 'projects/shop/apps/api', files: [] } } } }))),
    users: () => Promise.resolve([]),
    createPipeline: (...a: unknown[]) => createPipeline(...a),
    updatePipeline: (...a: unknown[]) => updatePipeline(...a),
    deletePipeline: vi.fn(),
  },
}))

async function setup(pipeline?: Pipeline) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider><PipelineForm pipeline={pipeline} onClose={() => undefined} /></ToastProvider>
      </QueryClientProvider>
    </I18nextProvider>,
  )
  return screen.getByRole('form')
}

const release = (env: string) => `projects/shop/apps/api/shop-${env}/release.yaml`

/** A pipeline of the application "api" as the hub keeps it. */
const stagesOf = (...names: string[]) => names.map((n) => ({ name: n, environment: `shop-${n}`, path: release(n) }))

const chooseApplication = async (dialog: HTMLElement) => {
  await within(dialog).findByLabelText('Application')
  await waitFor(() => expect(within(dialog).queryByText(/no application managed/)).not.toBeInTheDocument())
  await pick(dialog, 'Application', 'api')
}

/** Opens the balloon of the barrier before a port. */
const openRule = (dialog: HTMLElement, stage: string) => userEvent.click(within(dialog).getByRole('button', { name: new RegExp(`^Rule to get into ${stage}`) }))

const pick = async (dialog: HTMLElement, label: string, option: string) => {
  await userEvent.click(within(dialog).getByLabelText(label))
  await userEvent.click(await within(dialog).findByRole('option', { name: option }))
}

describe('PipelineForm', () => {
  beforeEach(() => { vi.clearAllMocks(); config.connected = true })

  it('promotes the release of an application, from one environment to the next', async () => {
    createPipeline.mockResolvedValue({ metadata: { namespace: 'default', name: 'api' }, spec: {} })
    const dialog = await setup()
    await chooseApplication(dialog)
    await openRule(dialog, 'shop-prod')
    await userEvent.click(within(dialog).getByLabelText('Who can approve shop-prod'))
    await userEvent.click(await within(dialog).findByRole('option', { name: 'shop-release' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create pipeline' }))

    await waitFor(() => expect(createPipeline).toHaveBeenCalled())
    const [ns, body] = createPipeline.mock.calls[0]
    expect(ns).toBe('proj-shop')
    expect(body.name).toBe('api')
    expect(body.spec).toMatchObject({ project: 'shop', repository: 'proacd-config', strategy: 'Commit' })
    expect(body.spec.stages.map((s: { path: string }) => s.path)).toEqual(['dev', 'stg', 'prod'].map(release))
    expect(body.spec.stages[2].approval).toEqual({ required: true, groups: ['shop-release'] })
    expect(within(dialog).queryByLabelText('Repository')).not.toBeInTheDocument()
  })

  it('sends the wait before a promotion as hours, and none for the first stage', async () => {
    createPipeline.mockResolvedValue({ metadata: { namespace: 'default', name: 'api' }, spec: {} })
    const dialog = await setup()
    await chooseApplication(dialog)
    expect(within(dialog).queryByLabelText('Wait before promoting shop-dev')).not.toBeInTheDocument()
    await openRule(dialog, 'shop-prod')
    await userEvent.click(within(dialog).getByRole('button', { name: /^Wait\b/ }))
    await userEvent.clear(within(dialog).getByLabelText('Wait before promoting shop-prod'))
    await userEvent.type(within(dialog).getByLabelText('Wait before promoting shop-prod'), '3')
    expect(within(dialog).getByText(/After 3 days healthy in shop-stg/)).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create pipeline' }))

    await waitFor(() => expect(createPipeline).toHaveBeenCalled())
    const stages = createPipeline.mock.calls[0][1].spec.stages
    expect(stages[0].promoteAfter).toBeUndefined()
    expect(stages[2].promoteAfter).toBe('72h')
  })

  it('builds the route from the dock and rehearses it up to the barrier', async () => {
    const dialog = await setup()
    await chooseApplication(dialog)
    await userEvent.click(within(dialog).getByRole('button', { name: 'Stage shop-dev' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Remove stage: shop-dev' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add shop-dev to the route' }))
    // It went to the end: the route is stg, prod, dev.
    expect(within(dialog).getByText(/goes to shop-stg first/)).toBeInTheDocument()

    await userEvent.click(within(dialog).getByRole('button', { name: 'Try the route' }))
    expect(await within(dialog).findByText(/Barrier closed/, undefined, { timeout: 3000 })).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Approve (rehearsal)' }))
    expect(await within(dialog).findByText(/Route complete/, undefined, { timeout: 3000 })).toBeInTheDocument()
    expect(createPipeline).not.toHaveBeenCalled()
  })

  it('asks for a configuration repository before anything', async () => {
    config.connected = false
    const dialog = await setup()
    expect(await within(dialog).findByText(/Connect a configuration repository first/)).toBeInTheDocument()
  })

  it('does not send a pipeline without stages', async () => {
    const dialog = await setup()
    await userEvent.type(within(dialog).getByLabelText(/^Name/), 'shop')
    expect(within(dialog).getByText(/No stages yet/)).toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create pipeline' }))
    expect(createPipeline).not.toHaveBeenCalled()
  })

  it('reorders and removes stages, and keeps what the form does not show', async () => {
    updatePipeline.mockResolvedValue({ metadata: { namespace: 'default', name: 'shop' }, spec: {} })
    const dialog = await setup({
      metadata: { namespace: 'default', name: 'shop', resourceVersion: '7' },
      spec: {
        project: 'shop', repository: 'proacd-config', branch: 'main', strategy: 'PullRequest',
        stages: stagesOf('dev', 'stg', 'prod').map((s) => (s.name === 'dev' ? { ...s, requireHealthy: false } : s)),
      },
    })
    await userEvent.click(within(dialog).getByRole('button', { name: 'Stage dev' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Move later: dev' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Stage prod' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Remove stage: prod' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(updatePipeline).toHaveBeenCalled())
    const [ns, name, body] = updatePipeline.mock.calls[0]
    expect([ns, name, body.resourceVersion]).toEqual(['default', 'shop', '7'])
    expect(body.spec.strategy).toBe('PullRequest')
    expect(body.spec.stages.map((s: { name: string; requireHealthy?: boolean }) => [s.name, s.requireHealthy])).toEqual([['stg', undefined], ['dev', false]])
  })

  describe('the token of the Git host', () => {
    const existing = (withToken: boolean): Pipeline => ({
      metadata: { namespace: 'default', name: 'shop', resourceVersion: '7' },
      spec: {
        project: 'shop', repository: 'proacd-config', branch: 'main', strategy: 'PullRequest',
        pullRequest: withToken ? { secretRef: { name: 'shop-pull-request' } } : undefined,
        stages: stagesOf('dev', 'stg'),
      },
    })

    it('is asked for only with the PullRequest strategy, and sent when typed', async () => {
      updatePipeline.mockResolvedValue({ metadata: { namespace: 'default', name: 'shop' }, spec: {} })
      const dialog = await setup(existing(false))
      expect(within(dialog).getByLabelText('Token of the Git host')).toHaveAttribute('type', 'password')
      await userEvent.type(within(dialog).getByLabelText('Token of the Git host'), 'glpat-abc')
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
      await waitFor(() => expect(updatePipeline).toHaveBeenCalled())
      const body = updatePipeline.mock.calls[0][2]
      expect(body.pullRequestToken).toBe('glpat-abc')
      expect(body.removePullRequestToken).toBeUndefined()
    })

    it('is hidden with the Commit strategy', async () => {
      const pipeline = existing(false)
      pipeline.spec.strategy = 'Commit'
      const dialog = await setup(pipeline)
      expect(within(dialog).queryByLabelText('Token of the Git host')).not.toBeInTheDocument()
    })

    it('says a token is saved, sends nothing when left alone, and can remove it', async () => {
      updatePipeline.mockResolvedValue({ metadata: { namespace: 'default', name: 'shop' }, spec: {} })
      const dialog = await setup(existing(true))
      expect(within(dialog).getByLabelText('Token of the Git host')).toHaveAttribute('placeholder', 'A token is saved. Type to replace it')
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
      await waitFor(() => expect(updatePipeline).toHaveBeenCalledTimes(1))
      expect(updatePipeline.mock.calls[0][2].pullRequestToken).toBeUndefined()
      expect(updatePipeline.mock.calls[0][2].removePullRequestToken).toBeUndefined()

      await userEvent.click(within(dialog).getByLabelText('Remove the saved token'))
      await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
      await waitFor(() => expect(updatePipeline).toHaveBeenCalledTimes(2))
      expect(updatePipeline.mock.calls[1][2].removePullRequestToken).toBe(true)
    })
  })
})

describe('PipelineForm image updates', () => {
  beforeEach(() => vi.clearAllMocks())

  const watching = (imageCheckInterval: string): Pipeline => ({
    metadata: { namespace: 'default', name: 'shop' },
    spec: {
      project: 'shop', repository: 'proacd-config', imageCheckInterval,
      images: [{ name: 'api', repository: 'ghcr.io/acme/api', policy: { semver: '^1' }, write: { key: 'image.tag' } }],
      stages: stagesOf('dev'),
    },
  }) as Pipeline

  it('keeps an untouched check interval, and saves a new one in minutes', async () => {
    updatePipeline.mockResolvedValue({ metadata: { namespace: 'default', name: 'shop' }, spec: {} })
    const dialog = await setup(watching('1m30s'))
    const field = within(dialog).getByLabelText(/^Check every/)
    expect(field).toHaveValue(1.5)
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(updatePipeline).toHaveBeenCalled())
    expect(updatePipeline.mock.calls[0][2].spec.imageCheckInterval).toBe('1m30s')

    await userEvent.clear(field)
    await userEvent.type(field, '10')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(updatePipeline).toHaveBeenCalledTimes(2))
    expect(updatePipeline.mock.calls[1][2].spec.imageCheckInterval).toBe('10m')
  })
})
