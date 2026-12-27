import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { api } from '../api'
import '../i18n'
import { ApproveDialog, type Pending } from './ApproveDialog'

it('asks for the name of the tag when the image is named after its commit', async () => {
  vi.spyOn(api, 'stageChanges').mockResolvedValue({ from: 'dev', to: 'prod', proposal: 'p1', current: { image: 'v1.0.0' }, next: { image: 'a04989e4' }, files: [] })
  vi.spyOn(api, 'release').mockResolvedValue({ repository: 'code', tag: 'a04989e4', suggestedCommit: 'a04989e4', latest: 'v1.1.0' })
  const confirm = vi.fn()
  const pending = {
    pipeline: { metadata: { namespace: 'proj-shop', name: 'api' }, spec: { stages: [{ name: 'prod', createTag: { repository: 'code', image: 'ghcr.io/acme/api' } }] } },
    stage: 'prod', status: { name: 'prod', proposal: 'p1' },
  } as unknown as Pending
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ApproveDialog pending={pending} busy={false} error={null} onCancel={() => {}} onConfirm={confirm} />
    </QueryClientProvider>,
  )
  const name = await screen.findByPlaceholderText('v1.0.0')
  // The next fix is filled in, and another kind of version is one click away.
  expect((name as HTMLInputElement).value).toBe('v1.1.1')
  fireEvent.click(screen.getByRole('button', { name: /v1\.2\.0/, hidden: true }))
  expect((name as HTMLInputElement).value).toBe('v1.2.0')
  expect(screen.getByDisplayValue('a04989e4')).toBeTruthy()
  await waitFor(() => {
    fireEvent.submit(name.closest('form')!)
    expect(confirm).toHaveBeenCalledWith('a04989e4', 'v1.2.0')
  })
})
