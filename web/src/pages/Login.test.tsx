import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import '../i18n'
import { LoginError } from '../auth'
import { Login } from './Login'

describe('Login', () => {
  it('sends the user name and password that were typed', async () => {
    const signIn = vi.fn().mockResolvedValue(undefined)
    render(<Login signIn={signIn} />)
    await userEvent.type(screen.getByLabelText(/user name|usuário|usuario/i), ' dana ')
    await userEvent.type(screen.getByLabelText(/password|senha|contraseña/i), 'pass-1234')
    await userEvent.click(screen.getByRole('button', { name: /^(sign in|entrar|iniciar sesión)$/i }))
    expect(signIn).toHaveBeenCalledWith('dana', 'pass-1234')
  })

  it('says the user name or password is wrong, without saying which', async () => {
    const signIn = vi.fn().mockRejectedValue(new LoginError(401, 'invalid user name or password'))
    render(<Login signIn={signIn} />)
    await userEvent.type(screen.getByLabelText(/user name|usuário|usuario/i), 'dana')
    await userEvent.type(screen.getByLabelText(/password|senha|contraseña/i), 'nope')
    await userEvent.click(screen.getByRole('button', { name: /^(sign in|entrar|iniciar sesión)$/i }))
    await waitFor(() => expect(screen.getByRole('alert')).toBeInTheDocument())
  })

  it('offers single sign-on only when the hub has an identity provider', () => {
    const { rerender } = render(<Login signIn={vi.fn()} />)
    expect(screen.queryByRole('button', { name: /single sign-on|login único|inicio de sesión único/i })).toBeNull()
    rerender(<Login signIn={vi.fn()} sso={vi.fn()} />)
    expect(screen.getByRole('button', { name: /single sign-on|login único|inicio de sesión único/i })).toBeInTheDocument()
  })
})
