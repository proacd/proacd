import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18n from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { resources } from '../i18n'
import type { HubUser } from '../types'
import { Accounts } from './Accounts'
import { ToastProvider } from './Toast'

const users: HubUser[] = [
  { name: 'admin', displayName: 'Administrator', groups: ['proacd-admins'], disabled: false, ready: true, ownSecret: false, passwordSecret: 'admin-password' },
  { name: 'dana', displayName: 'Dana', groups: ['shop-devs'], disabled: false, ready: true, ownSecret: false, passwordSecret: 'dana-password' },
]
const createUser = vi.fn()
const deleteUser = vi.fn()
vi.mock('../api', () => ({
  api: {
    users: () => Promise.resolve(users),
    projects: () => Promise.resolve([]),
    createUser: (...a: unknown[]) => createUser(...a),
    updateUser: vi.fn().mockResolvedValue({ name: 'dana' }),
    deleteUser: (...a: unknown[]) => deleteUser(...a),
    resetPassword: vi.fn().mockResolvedValue({ name: 'dana', password: 'generated-Password-123' }),
  },
}))

async function setup() {
  const instance = i18n.createInstance()
  await instance.init({ resources, lng: 'en', fallbackLng: 'en', interpolation: { escapeValue: false } })
  render(
    <I18nextProvider i18n={instance}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ToastProvider><Accounts me="admin" /></ToastProvider>
      </QueryClientProvider>
    </I18nextProvider>,
  )
  await screen.findByText('Dana')
}

describe('Accounts', () => {
  beforeEach(() => vi.clearAllMocks())

  it('creates a user and shows the generated password once', async () => {
    createUser.mockResolvedValue({ name: 'rita', password: 'Xk3-generated-pass' })
    await setup()
    await userEvent.click(screen.getByRole('button', { name: /new user/i }))
    const dialog = screen.getByRole('dialog')
    await userEvent.type(within(dialog).getByLabelText(/^User name/), 'rita')
    await userEvent.type(within(dialog).getByLabelText('Groups', { selector: 'input' }), 'shop-release{Enter}')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create user' }))

    await waitFor(() => expect(createUser).toHaveBeenCalled())
    expect(createUser.mock.calls[0][0]).toMatchObject({ name: 'rita', groups: ['shop-release'], disabled: false })
    expect(createUser.mock.calls[0][0].password).toBeUndefined()
    expect(await screen.findByTestId('generated-password')).toHaveTextContent('Xk3-generated-pass')
  })

  it('does not let you delete or disable yourself', async () => {
    await setup()
    expect(screen.getByRole('button', { name: /delete: admin/i })).toBeDisabled()
    expect(screen.getByRole('button', { name: /delete: dana/i })).toBeEnabled()
  })

  it('asks before deleting a user', async () => {
    deleteUser.mockResolvedValue(undefined)
    await setup()
    await userEvent.click(screen.getByRole('button', { name: /delete: dana/i }))
    expect(deleteUser).not.toHaveBeenCalled()
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(deleteUser).toHaveBeenCalledWith('dana'))
  })

  it('closes a dialog with Escape', async () => {
    await setup()
    await userEvent.click(screen.getByRole('button', { name: /new user/i }))
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})
