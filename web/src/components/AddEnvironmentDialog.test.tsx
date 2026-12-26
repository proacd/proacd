import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { api } from '../api'
import '../i18n'
import type { Application } from '../types'
import type { Unit } from '../units'
import { AddEnvironmentDialog } from './AddEnvironmentDialog'

it('puts the new environment where it usually goes', async () => {
  const add = vi.spyOn(api, 'addEnvironment').mockResolvedValue({ application: 'web-stg' })
  const current = { metadata: { namespace: 'proj-shop', name: 'web-dev' }, spec: { project: 'shop', environment: 'dev' } } as Application
  const stages = [{ name: 'dev', environment: 'dev' }, { name: 'prod', environment: 'prod' }]
  const unit = { key: 'shop/web', name: 'web', project: 'shop', apps: [current], pipeline: { spec: { stages } } } as unknown as Unit
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AddEnvironmentDialog unit={unit} current={current} available={['stg']} onClose={() => {}} />
    </QueryClientProvider>,
  )
  fireEvent.submit(screen.getByRole('dialog', { hidden: true }).querySelector('form')!)
  await waitFor(() => expect(add).toHaveBeenCalledWith('proj-shop', 'web-dev', { environment: 'stg', after: 'dev', values: '' }))
})
