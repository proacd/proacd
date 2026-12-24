import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import '../i18n'
import { ServiceDialog } from './ServiceDialog'
import { ToastProvider } from './Toast'

const createService = vi.fn().mockResolvedValue({ applications: [] })
vi.mock('../api', () => ({
  api: {
    me: () => Promise.resolve({ admin: true, projects: [] }),
    projects: () => Promise.resolve([{ metadata: { name: 'shop' }, spec: {} }]),
    environments: () => Promise.resolve([{ metadata: { name: 'prod' }, spec: { project: 'shop' } }, { metadata: { name: 'dev' }, spec: { project: 'shop' } }]),
    repositories: () => Promise.resolve([{ name: 'shop-api' }, { name: 'proacd-config' }]),
    configRepository: () => Promise.resolve({ connected: true, name: 'proacd-config' }),
    createService: (...a: unknown[]) => createService(...a),
  },
}))

describe('ServiceDialog', () => {
  it('creates the application from the templates of its repository, in the order of the promotion', async () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ToastProvider><ServiceDialog onClose={() => {}} /></ToastProvider>
      </QueryClientProvider>,
    )
    await screen.findByLabelText('dev')
    fireEvent.click(screen.getByLabelText('Repository of the application'))
    // The configuration repository holds no templates.
    expect(screen.queryByRole('option', { name: 'proacd-config' })).toBeNull()
    fireEvent.click(await screen.findByRole('option', { name: 'shop-api' }))
    fireEvent.change(screen.getByLabelText('Name'), { target: { value: 'api' } })
    fireEvent.change(screen.getByLabelText('Image'), { target: { value: 'ghcr.io/acme/api' } })
    fireEvent.change(screen.getByLabelText('Version'), { target: { value: '1.0.0' } })
    // A parameter and its value, without writing YAML.
    fireEvent.change(screen.getByLabelText('New parameter in Only in prod'), { target: { value: 'replicas' } })
    fireEvent.change(screen.getByLabelText('Value of the new parameter in Only in prod'), { target: { value: '4' } })
    fireEvent.keyDown(screen.getByLabelText('Value of the new parameter in Only in prod'), { key: 'Enter' })
    expect(createService).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'Create application' }))
    await waitFor(() => expect(createService).toHaveBeenCalledWith({
      name: 'api', project: 'shop', image: 'ghcr.io/acme/api', tag: '1.0.0', values: '', automated: true, follow: true,
      source: { repository: 'shop-api', path: undefined, branch: undefined }, policy: undefined,
      environments: [{ environment: 'dev', values: '' }, { environment: 'prod', values: 'replicas: 4\n' }],
    }))
  })
})
