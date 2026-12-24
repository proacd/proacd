import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import '../i18n'
import type { Application } from '../types'
import { PauseButton } from './PauseButton'
import { ToastProvider } from './Toast'

const pauseApplication = vi.fn().mockResolvedValue(undefined)
vi.mock('../api', () => ({ api: { pauseApplication: (...a: unknown[]) => pauseApplication(...a) } }))

const show = (paused: boolean) => render(
  <QueryClientProvider client={new QueryClient()}>
    <ToastProvider>
      <PauseButton app={{ metadata: { namespace: 'proj-shop', name: 'web' }, spec: { paused } } as Application} />
    </ToastProvider>
  </QueryClientProvider>,
)

describe('PauseButton', () => {
  it.each([[false, 'Pause sync', true], [true, 'Resume sync', false]])('paused=%s', async (paused, label, asked) => {
    show(paused)
    fireEvent.click(screen.getByRole('button', { name: label }))
    await waitFor(() => expect(pauseApplication).toHaveBeenCalledWith('proj-shop', 'web', asked))
  })
})
