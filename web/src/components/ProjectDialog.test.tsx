import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { Project } from '../types'
import { ProjectDialog } from './ProjectDialog'
import { ToastProvider } from './Toast'

const project: Project = {
  metadata: { name: 'shop', namespace: 'default', resourceVersion: '7' },
  spec: {
    sourceRepositories: ['shop-config'],
    clusterResources: ['ClusterRole'],
    destinations: [{ cluster: 'dev', namespace: 'shop' }],
    roles: [{ name: 'dev', groups: ['shop-devs'], permissions: ['sync'] }],
  },
}
const updateProject = vi.fn()
vi.mock('../api', () => ({
  api: {
    environments: () => Promise.resolve([{ metadata: { name: 'shop-dev', namespace: 'default' }, spec: { project: 'shop' } }]),
    users: () => Promise.resolve([]),
    projects: () => Promise.resolve([project]),
    updateProject: (...a: unknown[]) => updateProject(...a),
    createProject: vi.fn(),
  },
}))

async function setup(hubAdmin: boolean) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter><ToastProvider><ProjectDialog project={project} hubAdmin={hubAdmin} onClose={() => undefined} /></ToastProvider></MemoryRouter>
      </QueryClientProvider>
    </I18nextProvider>,
  )
}

describe('ProjectDialog', () => {
  beforeEach(() => vi.clearAllMocks())

  it('adds a role and keeps what the form does not edit', async () => {
    updateProject.mockResolvedValue(project)
    await setup(true)
    await userEvent.click(screen.getByRole('button', { name: 'Add role' }))
    const dialog = screen.getByRole('dialog')
    const names = within(dialog).getAllByLabelText('Role name')
    await userEvent.type(names[1], 'release')
    await userEvent.type(within(dialog).getAllByLabelText(/^Groups release/)[0], 'shop-release{Enter}')
    await userEvent.click(within(dialog).getAllByLabelText('Approve')[1])
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(updateProject).toHaveBeenCalled())
    const [ns, name, spec, version] = updateProject.mock.calls[0]
    expect([ns, name, version]).toEqual(['default', 'shop', '7'])
    expect(spec.clusterResources).toEqual(['ClusterRole'])
    expect(spec.roles).toHaveLength(2)
    expect(spec.roles[1]).toMatchObject({ name: 'release', groups: ['shop-release'], permissions: ['view', 'approve'] })
  })

  it('leaves repositories and destinations read-only for a project administrator', async () => {
    await setup(false)
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByLabelText('Cluster')).toBeDisabled()
    expect(within(dialog).getByLabelText('Repositories')).toBeDisabled()
    expect(within(dialog).queryByRole('button', { name: /delete project/i })).toBeNull()
  })
})
