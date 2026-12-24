import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '../api'
import '../i18n'
import type { Application } from '../types'
import { SyncButton } from './SyncButton'
import { syncFinished } from './syncing'
import { ToastProvider } from './Toast'

const app = (status: Application['status'], name = 'web'): Application => ({
  metadata: { namespace: 'proj-shop', name },
  spec: { project: 'shop', source: { repository: 'r' }, destination: { cluster: 'in-cluster' } },
  status,
})

afterEach(() => vi.restoreAllMocks())

describe('syncFinished', () => {
  const failed = { conditions: [{ type: 'Ready', status: 'False', reason: 'SyncFailed', message: 'no' }] }
  const before = { since: 0, syncedAt: 't1', ready: 'null' }

  it('waits until the application says it was synced again', () => {
    expect(syncFinished(app({ lastSyncedAt: 't1' }), before, 1_000)).toBe(false)
    expect(syncFinished(app({ lastSyncedAt: 't2' }), before, 1_000)).toBe(true)
  })

  it('stops on a new failure, and a while after one that repeats', () => {
    expect(syncFinished(app({ lastSyncedAt: 't1', ...failed }), before, 1_000)).toBe(true)
    const repeated = { ...before, ready: JSON.stringify(failed.conditions[0]) }
    expect(syncFinished(app({ lastSyncedAt: 't1', ...failed }), repeated, 1_000)).toBe(false)
    expect(syncFinished(app({ lastSyncedAt: 't1', ...failed }), repeated, 30_000)).toBe(true)
  })
})

describe('SyncButton', () => {
  it('stays busy after the request is accepted, until the sync shows in the application', async () => {
    vi.spyOn(api, 'sync').mockResolvedValue()
    const client = new QueryClient()
    const view = (status: Application['status']) => (
      <QueryClientProvider client={client}>
        <ToastProvider>
          <SyncButton app={app(status, 'busy')} />
        </ToastProvider>
      </QueryClientProvider>
    )
    const { rerender } = render(view({ lastSyncedAt: 't1' }))
    await act(async () => { fireEvent.click(screen.getByRole('button')) })
    expect(screen.getByRole('button')).toBeDisabled()
    expect(screen.getByRole('button')).toHaveTextContent('Syncing')

    await act(async () => { rerender(view({ lastSyncedAt: 't2' })) })
    expect(screen.getByRole('button')).toBeEnabled()
  })
})
