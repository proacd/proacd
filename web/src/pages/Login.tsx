import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { LoginError } from '../auth'

interface Props {
  signIn: (username: string, password: string) => Promise<void>
  /** Present when the hub also has an identity provider. */
  sso?: () => void
}

/** The sign in form of the hub's own users. */
export function Login({ signIn, sso }: Props) {
  const { t } = useTranslation()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await signIn(username.trim(), password)
    } catch (err) {
      const status = err instanceof LoginError ? err.status : 0
      setError(status === 401 ? t('login.invalid') : status === 429 ? t('login.throttled') : t('login.failed'))
      setBusy(false)
    }
  }

  return (
    <main className="login">
      <form className="login__card" onSubmit={(e) => void submit(e)}>
        <div className="brand login__brand">
          <span className="brand__name">Proa<span>CD</span></span>
        </div>
        <h1 className="login__title">{t('login.title')}</h1>
        <label className="field">
          <span>{t('login.username')}</span>
          <input
            name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} required autoFocus
            value={username} onChange={(e) => setUsername(e.target.value)}
          />
        </label>
        <label className="field">
          <span>{t('login.password')}</span>
          <input
            name="password" type="password" autoComplete="current-password" required
            value={password} onChange={(e) => setPassword(e.target.value)}
          />
        </label>
        {error && <div className="alert alert--bad" role="alert"><p>{error}</p></div>}
        <button className="btn btn--primary login__submit" type="submit" disabled={busy || !username || !password} aria-busy={busy}>
          {busy ? t('login.signingIn') : t('login.submit')}
        </button>
        {sso && (
          <button className="btn login__sso" type="button" onClick={sso}>{t('login.sso')}</button>
        )}
      </form>
    </main>
  )
}
