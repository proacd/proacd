import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { Application } from '../types'
import { HistoryPanel } from './HistoryPanel'
import { ToastProvider } from './Toast'

const rollback = vi.fn()
vi.mock('../api', () => ({ api: { rollback: (...a: unknown[]) => rollback(...a) } }))

const sha = (s: string) => s.padEnd(40, '0')
const app = (automated: boolean, builtin = false): Application => ({
  metadata: { namespace: 'proj-shop', name: 'web' },
  spec: {
    project: 'shop', source: builtin ? { builtin: 'external-secrets' } : { repository: 'shop-config' }, destination: { cluster: 'dev' },
    syncPolicy: automated ? { automated: { selfHeal: true } } : undefined,
  },
  status: {
    revision: sha('bbbbbbb'),
    history: [
      { id: 1, revision: sha('aaaaaaa'), syncedAt: new Date().toISOString(), trigger: 'Automated' },
      { id: 2, revision: sha('bbbbbbb'), syncedAt: new Date().toISOString(), trigger: 'Manual', by: 'rita@acme.dev' },
    ],
  },
})

async function show(a: Application, canRollback = true) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient()}>
        <ToastProvider><HistoryPanel app={a} canRollback={canRollback} /></ToastProvider>
      </QueryClientProvider>
    </I18nextProvider>,
  )
}

describe('HistoryPanel', () => {
  beforeEach(() => rollback.mockReset())

  it('lists the syncs newest first, marks the current one and offers a rollback to the others', async () => {
    await show(app(false))
    const rows = screen.getAllByRole('row').slice(1)
    expect(rows).toHaveLength(2)
    expect(within(rows[0]).getByText('bbbbbbb')).toBeInTheDocument()
    expect(within(rows[0]).getByText('Current')).toBeInTheDocument()
    expect(within(rows[0]).getByText('rita@acme.dev')).toBeInTheDocument()
    expect(within(rows[0]).queryByRole('button')).not.toBeInTheDocument()
    expect(within(rows[1]).getByRole('button', { name: 'Roll back to aaaaaaa' })).toBeInTheDocument()
  })

  it('asks before rolling back, and sends the id', async () => {
    rollback.mockResolvedValue(undefined)
    await show(app(false))
    await userEvent.click(screen.getByRole('button', { name: 'Roll back to aaaaaaa' }))
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByText(/Git is not changed/)).toBeInTheDocument()
    expect(within(dialog).queryByLabelText(/Pause automatic sync/)).not.toBeInTheDocument()
    expect(rollback).not.toHaveBeenCalled()
    await userEvent.click(within(dialog).getByRole('button', { name: 'Roll back' }))
    await waitFor(() => expect(rollback).toHaveBeenCalledWith('proj-shop', 'web', { id: 1, pauseAutoSync: false }))
  })

  it('offers to pause automatic sync when it is on', async () => {
    rollback.mockResolvedValue(undefined)
    await show(app(true))
    await userEvent.click(screen.getByRole('button', { name: 'Roll back to aaaaaaa' }))
    const dialog = screen.getByRole('dialog')
    await userEvent.click(within(dialog).getByLabelText(/Pause automatic sync/))
    await userEvent.click(within(dialog).getByRole('button', { name: 'Roll back' }))
    await waitFor(() => expect(rollback).toHaveBeenCalledWith('proj-shop', 'web', { id: 1, pauseAutoSync: true }))
  })

  it('offers no rollback to who may not sync, nor for software the hub carries', async () => {
    await show(app(false), false)
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('offers no rollback for software the hub carries', async () => {
    await show(app(false, true))
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })
})
