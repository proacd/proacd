import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { RepositoryRef } from '../types'
import { RepositoryDialog } from './RepositoryDialog'
import { ToastProvider } from './Toast'

const createRepository = vi.fn()
const updateRepository = vi.fn()
vi.mock('../api', () => ({
  api: {
    createRepository: (...a: unknown[]) => createRepository(...a),
    updateRepository: (...a: unknown[]) => updateRepository(...a),
    deleteRepository: vi.fn(),
    sshKeys: () => Promise.resolve([{ name: 'gitlab', repositories: [] }]),
  },
}))

const saved: RepositoryRef = {
  namespace: 'default', name: 'billing', url: 'https://gitlab.com/acme/billing.git', provider: 'gitlab',
  hasCredentials: true, managedCredentials: true, applications: 2, resourceVersion: '5',
}

async function setup(repository?: RepositoryRef, namespace?: string) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider><RepositoryDialog repository={repository} namespace={namespace} onClose={() => undefined} /></ToastProvider>
      </QueryClientProvider>
    </I18nextProvider>,
  )
  return screen.getByRole('dialog')
}

describe('RepositoryDialog', () => {
  beforeEach(() => vi.clearAllMocks())

  it('creates a repository with the credentials typed', async () => {
    createRepository.mockResolvedValue({ ...saved })
    const dialog = await setup()
    await userEvent.type(within(dialog).getByLabelText(/^Name/), 'billing')
    await userEvent.type(within(dialog).getByLabelText(/^Address/), 'https://gitlab.com/acme/billing.git')
    await userEvent.click(within(dialog).getByLabelText('Git host'))
    await userEvent.click(within(dialog).getByRole('option', { name: 'GitLab' }))
    await userEvent.type(within(dialog).getByLabelText(/^User name(?! and)/), 'oauth2')
    await userEvent.type(within(dialog).getByLabelText(/^Token/), 'glpat-1234')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create repository' }))

    await waitFor(() => expect(createRepository).toHaveBeenCalled())
    const [ns, body] = createRepository.mock.calls[0]
    expect(ns).toBe('default')
    expect(body).toMatchObject({
      name: 'billing', spec: { url: 'https://gitlab.com/acme/billing.git', provider: 'gitlab' },
      credentials: { username: 'oauth2', token: 'glpat-1234' },
    })
  })

  it('creates the repository in the namespace of the hub', async () => {
    createRepository.mockResolvedValue({ ...saved })
    const dialog = await setup(undefined, 'proacd-system')
    await userEvent.type(within(dialog).getByLabelText(/^Name/), 'billing')
    await userEvent.type(within(dialog).getByLabelText(/^Address/), 'https://git.acme.dev/billing.git')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create repository' }))
    await waitFor(() => expect(createRepository).toHaveBeenCalled())
    expect(createRepository.mock.calls[0][0]).toBe('proacd-system')
  })

  it('asks for user name and password instead of a token when chosen', async () => {
    createRepository.mockResolvedValue({ ...saved })
    const dialog = await setup()
    await userEvent.type(within(dialog).getByLabelText(/^Name/), 'billing')
    await userEvent.type(within(dialog).getByLabelText(/^Address/), 'https://git.acme.dev/billing.git')
    expect(within(dialog).queryByLabelText(/^Password/)).not.toBeInTheDocument()
    await userEvent.click(within(dialog).getByLabelText(/^User name and password/))
    expect(within(dialog).queryByLabelText(/^Token/)).not.toBeInTheDocument()
    await userEvent.type(within(dialog).getByLabelText(/^User name(?! and)/), 'rita')
    await userEvent.type(within(dialog).getByLabelText(/^Password/), 's3cret')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create repository' }))
    await waitFor(() => expect(createRepository).toHaveBeenCalled())
    expect(createRepository.mock.calls[0][1].credentials).toEqual({ username: 'rita', password: 's3cret' })
  })

  it('shows the key and known_hosts for an SSH address, and no token or TLS option', async () => {
    createRepository.mockResolvedValue({ ...saved })
    const dialog = await setup()
    await userEvent.type(within(dialog).getByLabelText(/^Name/), 'billing')
    await userEvent.type(within(dialog).getByLabelText(/^Address/), 'git@github.com:acme/billing.git')
    expect(within(dialog).queryByLabelText(/^Token/)).not.toBeInTheDocument()
    expect(within(dialog).queryByLabelText(/Do not verify the TLS/)).not.toBeInTheDocument()
    await userEvent.type(within(dialog).getByLabelText(/^Private key/), '-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----')
    await userEvent.type(within(dialog).getByLabelText(/^Server host keys/), 'github.com ssh-ed25519 AAAA')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create repository' }))
    await waitFor(() => expect(createRepository).toHaveBeenCalled())
    const body = createRepository.mock.calls[0][1]
    expect(body.credentials.sshPrivateKey).toMatch(/^-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----\n$/)
    expect(body.credentials.knownHosts).toBe('github.com ssh-ed25519 AAAA')
    expect(body.spec.insecureSkipTLSVerify).toBeUndefined()
  })

  it('keeps the saved credentials when it is only the address that changes', async () => {
    updateRepository.mockResolvedValue(saved)
    const dialog = await setup(saved)
    expect(within(dialog).getByText(/credentials are saved/i)).toBeInTheDocument()
    const address = within(dialog).getByLabelText(/^Address/)
    await userEvent.clear(address)
    await userEvent.type(address, 'https://gitlab.com/acme/billing-v2.git')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))

    await waitFor(() => expect(updateRepository).toHaveBeenCalled())
    const [ns, name, body] = updateRepository.mock.calls[0]
    expect([ns, name]).toEqual(['default', 'billing'])
    expect(body.credentials).toBeUndefined()
    expect(body.removeCredentials).toBeUndefined()
    expect(body.resourceVersion).toBe('5')
    expect(body.spec.url).toBe('https://gitlab.com/acme/billing-v2.git')
  })

  it('removes the saved credentials when asked', async () => {
    updateRepository.mockResolvedValue({ ...saved, hasCredentials: false })
    const dialog = await setup(saved)
    await userEvent.click(within(dialog).getByLabelText('Remove the saved credentials'))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(updateRepository).toHaveBeenCalled())
    expect(updateRepository.mock.calls[0][2].removeCredentials).toBe(true)
  })

  it('shows what the hub refuses', async () => {
    createRepository.mockImplementation(() => Promise.reject(new Error('the address must start with https://')))
    const dialog = await setup()
    await userEvent.type(within(dialog).getByLabelText(/^Name/), 'x')
    await userEvent.type(within(dialog).getByLabelText(/^Address/), 'file:///etc')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create repository' }))
    expect(await within(dialog).findByText(/must start with https/)).toBeInTheDocument()
  })

  it('uses a saved key for an SSH address, with nothing typed', async () => {
    createRepository.mockResolvedValue({ ...saved })
    const dialog = await setup()
    await userEvent.type(within(dialog).getByLabelText(/^Name/), 'api')
    await userEvent.type(within(dialog).getByLabelText(/^Address/), 'git@gitlab.com:acme/api.git')
    await userEvent.click(within(dialog).getByRole('combobox', { name: 'Saved key' }))
    await userEvent.click(await within(dialog).findByRole('option', { name: 'gitlab' }))
    expect(within(dialog).queryByLabelText(/^Private key|^SSH private key/)).toBeNull()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create repository' }))

    await waitFor(() => expect(createRepository).toHaveBeenCalled())
    const [, body] = createRepository.mock.calls[0]
    expect(body.spec).toMatchObject({ url: 'git@gitlab.com:acme/api.git', sshKey: 'gitlab' })
    expect(body.credentials).toBeUndefined()
  })
})
