import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import { CommandPalette, type Command } from './CommandPalette'

vi.mock('../api', () => ({
  api: {
    applications: () => Promise.resolve([{ metadata: { name: 'gateway', namespace: 'proj-payments' }, spec: { project: 'payments', source: {}, destination: {} } }]),
    projects: () => Promise.resolve([]),
    pipelines: () => Promise.resolve([]),
  },
}))

const pages: Command[] = [
  { to: '/overview', icon: 'overview', label: 'Overview', group: 'Pages' },
  { to: '/applications', icon: 'apps', label: 'Aplicações', group: 'Pages' },
]
const onClose = vi.fn()
const Where = () => <output>{useLocation().pathname}</output>

async function setup() {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter><CommandPalette pages={pages} onClose={onClose} /><Where /></MemoryRouter>
      </QueryClientProvider>
    </I18nextProvider>,
  )
}

describe('CommandPalette', () => {
  it('finds without accents and goes there with the keyboard', async () => {
    await setup()
    await userEvent.keyboard('aplicacoes{Enter}')
    expect(screen.getByRole('status').textContent).toBe('/applications')
    expect(onClose).toHaveBeenCalled()
  })

  it('finds an application by its name and project', async () => {
    await setup()
    await screen.findByRole('option', { name: /gateway/ })
    await userEvent.keyboard('pay gate{Enter}')
    expect(screen.getByRole('status').textContent).toBe('/applications/proj-payments/gateway')
  })

  it('moves with the arrows', async () => {
    await setup()
    await userEvent.keyboard('{ArrowDown}{Enter}')
    expect(screen.getByRole('status').textContent).toBe('/applications')
  })
})
