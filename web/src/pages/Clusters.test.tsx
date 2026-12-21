import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { AddonStatus, Cluster } from '../types'
import { Clusters } from './Clusters'

const cluster = (name: string, externalSecrets?: AddonStatus): Cluster => ({
  metadata: { name, namespace: 'proacd-system' }, spec: {}, status: { connected: true },
  addons: externalSecrets && { externalSecrets },
})

const enableSecrets = vi.fn()
const disableSecrets = vi.fn()
let admin = true

vi.mock('../api', () => ({
  api: {
    me: () => Promise.resolve({ identity: { subject: 'a' }, admin, projects: [] }),
    enableSecrets: (...a: unknown[]) => enableSecrets(...a),
    disableSecrets: (...a: unknown[]) => disableSecrets(...a),
    clusters: () => Promise.resolve([
      cluster('mine', { state: 'Installed', version: 'v0.20.4', managedBy: 'ProaCD' }),
      cluster('theirs', { state: 'Installed', version: 'v0.19.2', managedBy: 'Others' }),
      cluster('bare', { state: 'NotInstalled' }),
      cluster('away', { state: 'Unknown' }),
    ]),
    applications: () => Promise.resolve([]),
  },
}))

const cardOf = async (name: string) => (await screen.findAllByText(name))[0].closest('article') as HTMLElement

async function show() {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient()}><Clusters /></QueryClientProvider>
    </I18nextProvider>,
  )
}

describe('Clusters', () => {
  beforeEach(() => { vi.clearAllMocks(); admin = true })

  it('lets an administrator enable secrets where they are not installed, after explaining the access', async () => {
    enableSecrets.mockResolvedValue({ application: 'external-secrets-bare' })
    await show()
    const card = await cardOf('bare')
    await userEvent.click(within(card).getByRole('button', { name: 'Enable secrets' }))
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByText(/read and write Secrets in every namespace/)).toBeInTheDocument()
    expect(enableSecrets).not.toHaveBeenCalled()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Enable secrets' }))
    await waitFor(() => expect(enableSecrets).toHaveBeenCalledWith('bare'))
  })

  it('offers to stop managing only what ProaCD installed, and nothing for the rest', async () => {
    disableSecrets.mockResolvedValue(undefined)
    await show()
    const mine = await cardOf('mine')
    expect(within(mine).getByRole('button', { name: 'Stop managing' })).toBeInTheDocument()
    for (const other of ['theirs', 'away']) {
      expect(within(await cardOf(other)).queryByRole('button')).not.toBeInTheDocument()
    }
  })

  it('shows no action to those who do not administer the hub', async () => {
    admin = false
    await show()
    await cardOf('bare')
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('says whether each cluster has External Secrets, and who installed it', async () => {
    const instance = i18n.createInstance()
    await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
    render(
      <I18nextProvider i18n={instance}>
        <QueryClientProvider client={new QueryClient()}><Clusters /></QueryClientProvider>
      </I18nextProvider>,
    )
    expect(await screen.findByText('v0.20.4 · installed by ProaCD')).toBeInTheDocument()
    expect(screen.getByText('v0.19.2 · installed elsewhere')).toBeInTheDocument()
    expect(screen.getByText('Not installed')).toBeInTheDocument()
    expect(screen.getByText('Unknown')).toBeInTheDocument()
  })
})
