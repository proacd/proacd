import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { Environment, Pipeline, Project } from '../types'
import { PipelineDialog } from './PipelineDialog'
import { ToastProvider } from './Toast'

const createPipeline = vi.fn()
const updatePipeline = vi.fn()
const createEnvironment = vi.fn()
const config = { connected: false, name: 'proacd-config' }

const project: Project = {
  metadata: { namespace: 'default', name: 'shop' },
  spec: { sourceRepositories: ['shop-config'], destinations: [{ cluster: '*' }], roles: [{ name: 'release', groups: ['shop-release'], permissions: ['approve'] }] },
} as Project
const envs: Environment[] = ['dev', 'stg', 'prod'].map((n) => ({ metadata: { namespace: 'default', name: `shop-${n}` }, spec: { project: 'shop', cluster: 'dev' } }))

vi.mock('../api', () => ({
  api: {
    me: () => Promise.resolve({ identity: { subject: 'a' }, admin: false, projects: [{ namespace: 'default', name: 'shop', permissions: ['admin'] }] }),
    projects: () => Promise.resolve([project]),
    repositories: () => Promise.resolve([...(config.connected ? [{ namespace: 'default', name: 'proacd-config', url: 'u', applications: 0 }] : []), { namespace: 'default', name: 'shop-config', url: 'u', applications: 0 }, { namespace: 'default', name: 'other', url: 'u', applications: 0 }]),
    environments: () => Promise.resolve(envs),
    configRepository: () => Promise.resolve(config),
    applications: () => Promise.resolve(['prod', 'dev'].map((n) => ({ metadata: { name: `api-shop-${n}` }, spec: { project: 'shop', environment: `shop-${n}`, source: { repository: 'proacd-config', path: 'projects/shop/apps/api' } } }))),
    clusters: () => Promise.resolve([]),
    users: () => Promise.resolve([]),
    createPipeline: (...a: unknown[]) => createPipeline(...a),
    updatePipeline: (...a: unknown[]) => updatePipeline(...a),
    createEnvironment: (...a: unknown[]) => createEnvironment(...a),
    deletePipeline: vi.fn(),
  },
}))

async function setup(pipeline?: Pipeline) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider><PipelineDialog pipeline={pipeline} onClose={() => undefined} /></ToastProvider>
      </QueryClientProvider>
    </I18nextProvider>,
  )
  return screen.getByRole('dialog')
}

const pick = async (dialog: HTMLElement, label: string, option: string) => {
  await userEvent.click(within(dialog).getByLabelText(label))
  await userEvent.click(await within(dialog).findByRole('option', { name: option }))
}

describe('PipelineDialog', () => {
  beforeEach(() => { vi.clearAllMocks(); config.connected = false })

  it('promotes the version file of a service of the configuration repository', async () => {
    config.connected = true
    createPipeline.mockResolvedValue({ metadata: { namespace: 'default', name: 'api' }, spec: {} })
    const dialog = await setup()
    await within(dialog).findByLabelText('Service')
    await pick(dialog, 'Service', 'api')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create pipeline' }))
    await waitFor(() => expect(createPipeline).toHaveBeenCalled())
    const sent = createPipeline.mock.calls[0][1]
    expect(sent.name).toBe('api')
    expect(sent.spec).toMatchObject({ repository: 'proacd-config', layout: 'File', strategy: 'Commit' })
    expect(sent.spec.stages.map((s: { path: string }) => s.path)).toEqual(['projects/shop/apps/api/shop-dev/release.yaml', 'projects/shop/apps/api/shop-prod/release.yaml'])
    expect(sent.spec.stages[1].approval).toEqual({ required: true, groups: [] })
  })

  it('creates a pipeline with its stages in order, an approval and the repository of the project', async () => {
    createPipeline.mockResolvedValue({ metadata: { namespace: 'default', name: 'shop' }, spec: {} })
    const dialog = await setup()
    await userEvent.type(within(dialog).getByLabelText(/^Name/), 'shop')
    // The only project the person administers is already chosen, and only its repository is offered.
    await userEvent.click(within(dialog).getByLabelText('Repository'))
    expect(await within(dialog).findAllByRole('option')).toHaveLength(1)
    await userEvent.keyboard('{Escape}')

    await userEvent.click(within(dialog).getByRole('button', { name: 'Add stage' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add stage' }))
    const names = within(dialog).getAllByLabelText('Stage name (dev, stg, prod)')
    await userEvent.type(names[0], 'dev')
    await userEvent.type(names[1], 'prod')
    await userEvent.type(within(dialog).getByLabelText('Folder dev'), 'envs/dev')
    await userEvent.type(within(dialog).getByLabelText('Folder prod'), 'envs/prod')
    await pick(dialog, 'Environment prod', 'shop-prod')
    await userEvent.click(within(dialog).getAllByLabelText(/^Needs approval/)[1])
    await userEvent.click(within(dialog).getByLabelText('Who can approve prod'))
    await userEvent.click(await within(dialog).findByRole('option', { name: 'shop-release' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create pipeline' }))

    await waitFor(() => expect(createPipeline).toHaveBeenCalled())
    const [ns, body] = createPipeline.mock.calls[0]
    expect(ns).toBe('proj-shop')
    expect(body.name).toBe('shop')
    expect(body.spec).toMatchObject({ project: 'shop', repository: 'shop-config', branch: 'main', strategy: 'Commit', files: ['image.yaml'] })
    expect(body.spec.stages).toEqual([
      { name: 'dev', environment: 'shop-dev', path: 'envs/dev', approval: undefined },
      { name: 'prod', environment: 'shop-prod', path: 'envs/prod', approval: { required: true, groups: ['shop-release'] } },
    ])
  })

  it('sends the wait before a promotion as hours, and none for the first stage', async () => {
    createPipeline.mockResolvedValue({ metadata: { namespace: 'default', name: 'shop' }, spec: {} })
    const dialog = await setup()
    await userEvent.type(within(dialog).getByLabelText(/^Name/), 'shop')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add stage' }))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add stage' }))
    const names = within(dialog).getAllByLabelText('Stage name (dev, stg, prod)')
    await userEvent.type(names[0], 'dev')
    await userEvent.type(names[1], 'prod')
    await userEvent.type(within(dialog).getByLabelText('Folder dev'), 'envs/dev')
    await userEvent.type(within(dialog).getByLabelText('Folder prod'), 'envs/prod')
    await pick(dialog, 'Environment prod', 'shop-prod')
    expect(within(dialog).queryByLabelText('Wait before promoting dev')).not.toBeInTheDocument()
    await userEvent.type(within(dialog).getByLabelText('Wait before promoting prod'), '3')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create pipeline' }))

    await waitFor(() => expect(createPipeline).toHaveBeenCalled())
    const stages = createPipeline.mock.calls[0][1].spec.stages
    expect(stages[0].promoteAfter).toBeUndefined()
    expect(stages[1].promoteAfter).toBe('72h')
  })

  it('promotes one file per stage with the File layout, and sends no list of files', async () => {
    createPipeline.mockResolvedValue({ metadata: { namespace: 'default', name: 'helm' }, spec: {} })
    const dialog = await setup()
    await userEvent.type(within(dialog).getByLabelText(/^Name/), 'helm')
    await userEvent.click(within(dialog).getByLabelText('How a stage keeps what is promoted'))
    await userEvent.click(await within(dialog).findByRole('option', { name: 'A file per stage' }))
    expect(within(dialog).queryByLabelText('Files to copy')).not.toBeInTheDocument()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Add stage' }))
    await userEvent.type(within(dialog).getByLabelText('Stage name (dev, stg, prod)'), 'dev')
    await userEvent.type(within(dialog).getByLabelText('File dev'), 'charts/app/values-dev.yaml')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create pipeline' }))
    await waitFor(() => expect(createPipeline).toHaveBeenCalled())
    const spec = createPipeline.mock.calls[0][1].spec
    expect(spec).toMatchObject({ layout: 'File', files: undefined })
    expect(spec.stages[0].path).toBe('charts/app/values-dev.yaml')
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
        project: 'shop', repository: 'shop-config', branch: 'main', strategy: 'PullRequest', files: ['image.yaml'],
        stages: [{ name: 'dev', environment: 'shop-dev', path: 'envs/dev', requireHealthy: false }, { name: 'stg', environment: 'shop-stg', path: 'envs/stg' }, { name: 'prod', environment: 'shop-prod', path: 'envs/prod' }],
      },
    })
    await userEvent.click(within(dialog).getByRole('button', { name: 'Move down: dev' }))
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
        project: 'shop', repository: 'shop-config', branch: 'main', strategy: 'PullRequest', files: ['image.yaml'],
        pullRequest: withToken ? { secretRef: { name: 'shop-pull-request' } } : undefined,
        stages: [{ name: 'dev', environment: 'shop-dev', path: 'envs/dev' }, { name: 'stg', environment: 'shop-stg', path: 'envs/stg' }],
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

  it('creates an environment from the form and uses it in a stage', async () => {
    createEnvironment.mockResolvedValue({ metadata: { namespace: 'default', name: 'shop-qa' }, spec: { project: 'shop' } })
    const dialog = await setup()
    await userEvent.click(within(dialog).getByRole('button', { name: 'New environment' }))
    const dialogs = screen.getAllByRole('dialog')
    const env = dialogs[dialogs.length - 1]
    await userEvent.type(within(env).getByLabelText(/^Name(?!space)/), 'shop-qa')
    await userEvent.click(within(env).getByLabelText('Cluster'))
    await userEvent.click(await within(env).findByRole('option', { name: 'in-cluster' }))
    await userEvent.click(within(env).getByRole('button', { name: 'Create environment' }))

    await waitFor(() => expect(createEnvironment).toHaveBeenCalled())
    expect(createEnvironment.mock.calls[0][1]).toMatchObject({ name: 'shop-qa', spec: { project: 'shop', cluster: 'in-cluster' } })
    await waitFor(() => expect(screen.getAllByRole('dialog')).toHaveLength(1))
    expect(within(screen.getByRole('dialog')).getAllByLabelText('Stage name (dev, stg, prod)')).toHaveLength(1)
  })
})

describe('PipelineDialog image updates', () => {
  beforeEach(() => vi.clearAllMocks())

  const watching = (imageCheckInterval: string): Pipeline => ({
    metadata: { namespace: 'default', name: 'shop' },
    spec: {
      project: 'shop', repository: 'shop-config', imageCheckInterval,
      images: [{ name: 'api', repository: 'ghcr.io/acme/api', policy: { semver: '^1' }, write: { file: 'image.yaml', key: 'image.tag' } }],
      stages: [{ name: 'dev', environment: 'shop-dev', path: 'envs/dev' }],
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
