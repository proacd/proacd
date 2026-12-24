import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import '../i18n'
import { parseEnv, ServiceDialog } from './ServiceDialog'
import { ToastProvider } from './Toast'

const createService = vi.fn().mockResolvedValue({ applications: [] })
vi.mock('../api', () => ({
  api: {
    me: () => Promise.resolve({ admin: true, projects: [] }),
    projects: () => Promise.resolve([{ metadata: { name: 'shop' }, spec: {} }]),
    environments: () => Promise.resolve([{ metadata: { name: 'dev' }, spec: { project: 'shop' } }, { metadata: { name: 'prod' }, spec: { project: 'shop' } }]),
    createService: (...a: unknown[]) => createService(...a),
  },
}))

describe('ServiceDialog', () => {
  it('reads variables line by line', () => {
    expect(parseEnv('A=1\n\nB=x=y\nC')).toEqual({ A: '1', B: 'x=y', C: '' })
  })

  it('creates the service in the environments that are checked', async () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ToastProvider><ServiceDialog onClose={() => {}} /></ToastProvider>
      </QueryClientProvider>,
    )
    await screen.findByLabelText('dev')
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'api' } })
    fireEvent.change(screen.getByLabelText('Image'), { target: { value: 'ghcr.io/acme/api' } })
    fireEvent.change(screen.getByLabelText('Version'), { target: { value: '1.0.0' } })
    fireEvent.click(screen.getByLabelText('dev'))
    fireEvent.change(screen.getByLabelText('Replicas prod'), { target: { value: '4' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create application' }))
    await waitFor(() => expect(createService).toHaveBeenCalledWith({
      name: 'api', project: 'shop', image: 'ghcr.io/acme/api', tag: '1.0.0', port: 8080, env: {}, automated: true,
      environments: [{ environment: 'prod', replicas: 4, domain: undefined }],
    }))
  })
})
