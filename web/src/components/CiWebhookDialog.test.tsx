import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { api } from '../api'
import '../i18n'
import type { Pipeline } from '../types'
import { CiWebhookDialog } from './CiWebhookDialog'

it('shows the token once and how to use it in each CI', async () => {
  const path = '/api/v1/deploy/proj-shop/api'
  vi.spyOn(api, 'deployWebhook').mockResolvedValue({ enabled: false, path, environment: 'dev' })
  vi.spyOn(api, 'createDeployWebhook').mockResolvedValue({ enabled: true, path, environment: 'dev', token: 'proa_abc' })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <CiWebhookDialog pipeline={{ metadata: { namespace: 'proj-shop', name: 'api' } } as Pipeline} onClose={() => {}} />
    </QueryClientProvider>,
  )
  const create = await screen.findByRole('button', { name: /generate/i, hidden: true })
  await vi.waitFor(() => expect((create as HTMLButtonElement).disabled).toBe(false))
  fireEvent.click(create)
  expect(await screen.findByDisplayValue('proa_abc')).toBeTruthy()
  expect(screen.getByLabelText('GitHub Actions', { selector: 'pre' }).textContent).toContain(`${window.location.origin}${path}`)
  fireEvent.click(screen.getByRole('button', { name: 'GitLab CI', hidden: true }))
  expect(screen.getByLabelText('GitLab CI', { selector: 'pre' }).textContent).toContain('$CI_COMMIT_SHORT_SHA')
})
