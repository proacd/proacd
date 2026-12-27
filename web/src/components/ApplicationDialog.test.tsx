import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { Application, Cluster, Environment, Project } from '../types'
import { ApplicationDialog } from './ApplicationDialog'
import { ToastProvider } from './Toast'

const meta = (name: string) => ({ name, namespace: 'default', resourceVersion: '3' })
const project: Project = {
  metadata: meta('shop'),
  spec: { sourceRepositories: ['shop-config'], destinations: [{ cluster: 'dev', namespace: '*' }] },
}
const cluster = (name: string): Cluster => ({ metadata: meta(name), spec: {} })
let environments: Environment[] = []
const createApplication = vi.fn()
const updateApplication = vi.fn()
const createRepository = vi.fn()
const updateProject = vi.fn()
let admin = false
let allowed: Project | undefined
let added: { namespace: string; name: string; url: string }[] = []
vi.mock('../api', () => ({
  api: {
    me: () => Promise.resolve({ identity: { subject: 'pam' }, admin, projects: [{ namespace: 'default', name: 'shop', permissions: ['view', 'admin'] }] }),
    projects: () => Promise.resolve([allowed ?? project, { metadata: meta('secret'), spec: {} }]),
    repositories: () => Promise.resolve([
      { namespace: 'default', name: 'shop-config', url: 'https://example.com/shop.git' },
      { namespace: 'default', name: 'other-config', url: 'https://example.com/other.git' },
      ...added,
    ]),
    clusters: () => Promise.resolve([cluster('dev'), cluster('prod')]),
    environments: () => Promise.resolve(environments),
    createRepository: (...a: unknown[]) => createRepository(...a),
    updateProject: (...a: unknown[]) => updateProject(...a),
    createApplication: (...a: unknown[]) => createApplication(...a),
    updateApplication: (...a: unknown[]) => updateApplication(...a),
    deleteApplication: vi.fn(),
  },
}))

async function setup(application?: Application) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter><ToastProvider><ApplicationDialog application={application} onClose={() => undefined} /></ToastProvider></MemoryRouter>
      </QueryClientProvider>
    </I18nextProvider>,
  )
  return screen.getByRole('dialog')
}

describe('ApplicationDialog', () => {
  beforeEach(() => { vi.clearAllMocks(); environments = []; admin = false; allowed = undefined; added = [] })

  it('deploys to an environment of the project, which says the cluster and the namespace', async () => {
    environments = [
      { metadata: meta('shop-dev'), spec: { project: 'shop', cluster: 'dev', namespace: 'shop' } },
      { metadata: meta('other-dev'), spec: { project: 'secret', cluster: 'prod', namespace: 'x' } },
    ]
    createApplication.mockResolvedValue({ metadata: meta('shop-api') })
    const dialog = await setup()
    await waitFor(() => expect(within(dialog).getByLabelText('Project')).toHaveValue('shop'))
    await waitFor(() => expect(within(dialog).getByLabelText('Where to deploy')).toHaveValue('shop-dev'))
    // Only the environments of the project are offered, and the cluster and namespace are not asked.
    await userEvent.click(within(dialog).getByLabelText('Where to deploy'))
    const names = within(within(dialog).getByRole('listbox', { name: 'Where to deploy' })).getAllByRole('option').map((o) => o.textContent)
    await userEvent.keyboard('{Escape}')
    expect(names).toEqual(['shop-dev', 'Other destination (cluster and namespace)'])
    expect(within(dialog).queryByLabelText('Cluster')).not.toBeInTheDocument()
    expect(within(dialog).getByText(/Deploys to dev \/ shop/)).toBeInTheDocument()

    await userEvent.type(within(dialog).getByLabelText(/^Name(?!space)/), 'shop-api')
    await waitFor(async () => {
      await userEvent.click(within(dialog).getByLabelText('Repository'))
      expect(within(dialog).queryAllByRole('option').length).toBeGreaterThan(0)
      await userEvent.keyboard('{Escape}')
    })
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create application' }))
    await waitFor(() => expect(createApplication).toHaveBeenCalled())
    const spec = createApplication.mock.calls[0][2]
    expect(spec.environment).toBe('shop-dev')
    expect(spec.destination).toEqual({ cluster: 'dev', namespace: 'shop' })
  })

  it('says how to apply, and asks for the Helm options only with Helm', async () => {
    createApplication.mockResolvedValue({ metadata: meta('shop-chart') })
    const dialog = await setup()
    await waitFor(() => expect(within(dialog).getByLabelText('Project')).toHaveValue('shop'))
    expect(within(dialog).getByLabelText('How to apply')).toHaveValue('Detect from the folder')
    expect(within(dialog).queryByLabelText(/^Release name/)).not.toBeInTheDocument()
    await userEvent.click(within(dialog).getByLabelText('How to apply'))
    await userEvent.click(await within(dialog).findByRole('option', { name: 'Helm' }))
    await userEvent.type(within(dialog).getByLabelText(/^Release name/), 'shop')
    await userEvent.type(within(dialog).getByLabelText('Values files'), 'values-dev.yaml{Enter}')
    await userEvent.type(within(dialog).getByLabelText(/^Name(?!space)/), 'shop-chart')
    await userEvent.type(within(dialog).getByLabelText(/^Namespace/), 'shop')
    await waitFor(async () => {
      await userEvent.click(within(dialog).getByLabelText('Repository'))
      expect(within(dialog).queryAllByRole('option').length).toBeGreaterThan(0)
      await userEvent.keyboard('{Escape}')
    })
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create application' }))
    await waitFor(() => expect(createApplication).toHaveBeenCalled())
    const source = createApplication.mock.calls[0][2].source
    expect(source).toMatchObject({ type: 'Helm', helm: { releaseName: 'shop', valueFiles: ['values-dev.yaml'] } })
  })

  it('lets the person choose the cluster and the namespace instead of an environment', async () => {
    environments = [{ metadata: meta('shop-dev'), spec: { project: 'shop', cluster: 'dev', namespace: 'shop' } }]
    const dialog = await setup()
    await waitFor(() => expect(within(dialog).getByLabelText('Where to deploy')).toHaveValue('shop-dev'))
    await userEvent.click(within(dialog).getByLabelText('Where to deploy'))
    await userEvent.click(await within(dialog).findByRole('option', { name: 'Other destination (cluster and namespace)' }))
    expect(within(dialog).getByLabelText('Cluster')).toBeInTheDocument()
    expect(within(dialog).getByLabelText(/^Namespace/)).toBeInTheDocument()
  })

  it('offers only the repositories and clusters the project allows, and creates the application', async () => {
    createApplication.mockResolvedValue({ metadata: meta('shop-dev') })
    const dialog = await setup()
    // Only the project the person administers is offered; it is chosen when it is the only one.
    const projectSelect = within(dialog).getByLabelText('Project')
    await waitFor(() => expect(projectSelect).toHaveValue('shop'))
    // What can be picked in a field is what its list shows when it opens.
    const choices = async (field: string) => {
      await userEvent.click(within(dialog).getByLabelText(field))
      const names = within(within(dialog).getByRole('listbox', { name: field })).getAllByRole('option').map((o) => o.textContent)
      await userEvent.keyboard('{Escape}')
      return names
    }
    // Only the project the person administers is offered.
    expect(await choices('Project')).toEqual(['shop'])
    await waitFor(async () => expect(await choices('Repository')).toEqual(['shop-config']))
    expect(await choices('Cluster')).toEqual(['dev'])
    // in-cluster is not in the project's destinations, so it is not offered either.

    await userEvent.type(within(dialog).getByLabelText(/^Name(?!space)/), 'shop-dev')
    await userEvent.type(within(dialog).getByLabelText(/^Folder in the repository/), 'envs/dev')
    await userEvent.type(within(dialog).getByLabelText(/^Branch, tag or commit/), 'main')
    await userEvent.type(within(dialog).getByLabelText(/^Namespace/), 'shop')
    await userEvent.click(within(dialog).getByLabelText(/^Automatic/))
    await userEvent.click(within(dialog).getByLabelText('Delete what is no longer in Git'))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create application' }))

    await waitFor(() => expect(createApplication).toHaveBeenCalled())
    const [ns, name, spec] = createApplication.mock.calls[0]
    expect([ns, name]).toEqual(['proj-shop', 'shop-dev'])
    expect(spec).toEqual({
      project: 'shop',
      source: { repository: 'shop-config', path: 'envs/dev', targetRevision: 'main' },
      destination: { cluster: 'dev', namespace: 'shop' },
      deletionPolicy: 'Orphan',
      syncPolicy: { automated: { prune: true, selfHeal: false } },
    })
  })

  it('shows what the hub refuses', async () => {
    createApplication.mockRejectedValue(new Error('project "shop" does not allow cluster "dev"'))
    const dialog = await setup()
    await waitFor(() => expect(within(dialog).getByLabelText('Project')).toHaveValue('shop'))
    await userEvent.type(within(dialog).getByLabelText(/^Name(?!space)/), 'shop-dev')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create application' }))
    expect(await within(dialog).findByText(/does not allow cluster/)).toBeInTheDocument()
  })

  it('edits an application without losing what the form does not show', async () => {
    updateApplication.mockResolvedValue({ metadata: meta('web') })
    const app = {
      metadata: meta('web'),
      spec: {
        project: 'shop', source: { repository: 'shop-config', path: 'envs/dev', type: 'Helm' },
        destination: { cluster: 'dev', namespace: 'shop' }, deletionPolicy: 'Delete',
      },
    } as Application
    const dialog = await setup(app)
    expect(within(dialog).getByLabelText('Project')).toBeDisabled()
    await userEvent.type(within(dialog).getByLabelText(/^Branch, tag or commit/), 'release')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(updateApplication).toHaveBeenCalled())
    const [ns, name, spec, version] = updateApplication.mock.calls[0]
    expect([ns, name, version]).toEqual(['default', 'web', '3'])
    expect(spec.source).toEqual({ repository: 'shop-config', path: 'envs/dev', type: 'Helm', targetRevision: 'release' })
    expect(spec.deletionPolicy).toBe('Delete')
  })

  it('creates a repository without leaving the form, and lets the project use it', async () => {
    admin = true
    createRepository.mockImplementation(() => {
      added = [{ namespace: 'default', name: 'new-repo', url: 'https://example.com/new.git' }]
      return Promise.resolve(added[0])
    })
    // The hub answers with the project as saved, and lists it that way from then on.
    updateProject.mockImplementation(() => Promise.resolve(allowed = { ...project, spec: { ...project.spec, sourceRepositories: ['shop-config', 'new-repo'] } }))
    const dialog = await setup()
    await userEvent.type(within(dialog).getByRole('textbox', { name: /^Name(?!space)/ }), 'api')
    await userEvent.click(within(dialog).getByRole('combobox', { name: 'Project' }))
    await userEvent.click(screen.getByRole('option', { name: 'shop' }))
    await userEvent.click(await within(dialog).findByRole('button', { name: 'New repository' }))
    const inner = screen.getByRole('dialog', { name: 'New repository' })
    await userEvent.type(within(inner).getAllByRole('textbox', { name: /^Name(?!space)/ })[0], 'new-repo')
    await userEvent.type(within(inner).getByRole('textbox', { name: /^Address|^URL/ }), 'https://example.com/new.git')
    await userEvent.click(within(inner).getByRole('button', { name: /create/i }))
    await waitFor(() => expect(updateProject).toHaveBeenCalledWith(
      'default', 'shop', expect.objectContaining({ sourceRepositories: ['shop-config', 'new-repo'] }), '3'))
    expect(screen.queryByRole('dialog', { name: 'New repository' })).toBeNull()
    expect(createApplication).not.toHaveBeenCalled()
    expect(within(dialog).getByRole<HTMLInputElement>('textbox', { name: /^Name(?!space)/ }).value).toBe('api')
    await waitFor(() => expect(within(dialog).getByRole<HTMLInputElement>('combobox', { name: 'Repository' }).value).toBe('new-repo'))
  })

  it('closes only the dialog in front with Escape', async () => {
    admin = true
    const dialog = await setup()
    await userEvent.click(await within(dialog).findByRole('button', { name: 'New project' }))
    expect(screen.getByRole('dialog', { name: 'New project' })).toBeTruthy()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog', { name: 'New project' })).toBeNull()
    expect(screen.getByRole('dialog', { name: 'New application' })).toBeTruthy()
  })
})
