import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { I18nextProvider } from 'react-i18next'
import i18n from 'i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import { Pipelines } from './Pipelines'
import type { Pipeline } from '../types'

const pipeline: Pipeline = {
  metadata: { name: 'shop', namespace: 'default' },
  spec: {
    project: 'shop',
    stages: [
      { name: 'dev', environment: 'dev' },
      { name: 'prod', environment: 'prod', approval: { required: true } },
    ],
  },
  status: {
    stages: [
      { name: 'dev', phase: 'Healthy', revision: 'main' },
      { name: 'prod', phase: 'WaitingApproval', proposal: 'abc123def456', message: '1 file(s) differ' },
    ],
  },
}

const approve = vi.fn().mockResolvedValue(undefined)
vi.mock('../api', () => ({
  api: { pipelines: () => Promise.resolve([pipeline]), approve: (...a: unknown[]) => approve(...a) },
}))

async function setup(lang: string) {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: lang, fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <Pipelines />
      </QueryClientProvider>
    </I18nextProvider>,
  )
}

describe('Pipelines', () => {
  beforeEach(() => approve.mockClear())

  it('shows the stages and approves exactly the proposal that is shown', async () => {
    await setup('en')
    expect(await screen.findByText('Waiting for approval')).toBeInTheDocument()
    expect(screen.getByText('Healthy')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Approve' }))
    expect(screen.getByRole('dialog')).toHaveTextContent('abc123def456')
    expect(approve).not.toHaveBeenCalled()

    await userEvent.click(screen.getAllByRole('button', { name: 'Approve' })[1])
    await waitFor(() => expect(approve).toHaveBeenCalledWith('default', 'shop', 'prod', 'abc123def456'))
  })

  it('can be cancelled without approving', async () => {
    await setup('en')
    await userEvent.click(await screen.findByRole('button', { name: 'Approve' }))
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(approve).not.toHaveBeenCalled()
  })

  it('is translated', async () => {
    await setup('pt-BR')
    expect(await screen.findByText('Aguardando aprovação')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Aprovar' })).toBeInTheDocument()
  })
})
