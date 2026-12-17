import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { Application, Cluster, Project } from '../types'
import { ApplicationDialog } from './ApplicationDialog'
import { ToastProvider } from './Toast'

const meta = (name: string) => ({ name, namespace: 'default', resourceVersion: '3' })
const project: Project = {
  metadata: meta('shop'),
  spec: { sourceRepositories: ['shop-config'], destinations: [{ cluster: 'dev', namespace: '*' }] },
}
const cluster = (name: string): Cluster => ({ metadata: meta(name), spec: {} })
const createApplication = vi.fn()
const updateApplication = vi.fn()
vi.mock('../api', () => ({
  api: {
    me: () => Promise.resolve({ identity: { subject: 'pam' }, admin: false, projects: [{ namespace: 'default', name: 'shop', permissions: ['view', 'admin'] }] }),
    projects: () => Promise.resolve([project, { metadata: meta('secret'), spec: {} }]),
    repositories: () => Promise.resolve([
      { namespace: 'default', name: 'shop-config', url: 'https://example.com/shop.git' },
      { namespace: 'default', name: 'other-config', url: 'https://example.com/other.git' },
    ]),
    clusters: () => Promise.resolve([cluster('dev'), cluster('prod')]),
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
  beforeEach(() => vi.clearAllMocks())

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
    expect([ns, name]).toEqual(['default', 'shop-dev'])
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
})
