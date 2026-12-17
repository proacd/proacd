import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { RepositoryRef } from '../types'
import { ToastProvider } from './Toast'
import { WebhookPanel } from './WebhookPanel'

const createWebhook = vi.fn()
const deleteWebhook = vi.fn()
vi.mock('../api', () => ({ api: { createWebhook: (...a: unknown[]) => createWebhook(...a), deleteWebhook: (...a: unknown[]) => deleteWebhook(...a) } }))

const repo = (webhook?: boolean): RepositoryRef => ({ namespace: 'proacd-system', name: 'shop', url: 'u', hasCredentials: false, applications: 0, webhook })

async function setup(r: RepositoryRef) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient()}>
        <ToastProvider><WebhookPanel repository={r} /></ToastProvider>
      </QueryClientProvider>
    </I18nextProvider>,
  )
}

describe('WebhookPanel', () => {
  beforeEach(() => { createWebhook.mockReset(); deleteWebhook.mockReset() })

  it('creates a webhook and shows its address and secret once', async () => {
    createWebhook.mockResolvedValue({ path: '/api/v1/webhooks/proacd-system/shop', secret: 's3cret' })
    await setup(repo())
    expect(screen.queryByRole('button', { name: 'Remove webhook' })).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Create webhook' }))
    await waitFor(() => expect(screen.getByDisplayValue('s3cret')).toBeInTheDocument())
    expect(screen.getByDisplayValue(`${window.location.origin}/api/v1/webhooks/proacd-system/shop`)).toBeInTheDocument()
    expect(createWebhook).toHaveBeenCalledWith('proacd-system', 'shop')
    expect(screen.getByRole('button', { name: 'Make a new secret' })).toBeInTheDocument()
  })

  it('does not show the secret of a webhook that already exists, and removes it', async () => {
    deleteWebhook.mockResolvedValue(undefined)
    await setup(repo(true))
    expect(screen.queryByLabelText('Secret')).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Remove webhook' }))
    await waitFor(() => expect(deleteWebhook).toHaveBeenCalledWith('proacd-system', 'shop'))
  })
})
