import { UserManager, WebStorageStateStore, type User } from 'oidc-client-ts'
import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

type State =
  | { status: 'loading' }
  | { status: 'unconfigured' }
  | { status: 'error'; message: string }
  | { status: 'signedIn'; user: User; signOut: () => void }

const AuthContext = createContext<State>({ status: 'loading' })
const RETURN_KEY = 'proacd.return'

let manager: Promise<UserManager | null> | undefined

/** The user manager, built from what the hub says about its identity provider. */
export function getManager(): Promise<UserManager | null> {
  manager ??= (async () => {
    const res = await fetch('/api/v1/config')
    if (!res.ok) throw new Error(`config: HTTP ${res.status}`)
    const cfg = (await res.json()) as { issuer?: string; clientId?: string }
    if (!cfg.issuer || !cfg.clientId) return null
    return new UserManager({
      authority: cfg.issuer,
      client_id: cfg.clientId,
      redirect_uri: `${window.location.origin}/callback`,
      post_logout_redirect_uri: `${window.location.origin}/`,
      response_type: 'code',
      scope: 'openid profile email groups offline_access',
      // Tokens live in the tab only: closing it signs the user out of this browser.
      userStore: new WebStorageStateStore({ store: window.sessionStorage }),
      automaticSilentRenew: true,
    })
  })()
  return manager
}

/** Returns a valid ID token, or signs the user in again. */
export async function idToken(): Promise<string> {
  const m = await getManager()
  const user = await m?.getUser()
  if (!m || !user || user.expired) {
    sessionStorage.setItem(RETURN_KEY, window.location.pathname + window.location.search)
    await m?.signinRedirect()
    throw new Error('signing in')
  }
  return user.id_token ?? ''
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<State>({ status: 'loading' })

  useEffect(() => {
    if (import.meta.env.VITE_DEMO) {
      const user = { profile: { sub: 'rita', email: 'rita@acme.dev' } } as User
      setState({ status: 'signedIn', user, signOut: () => undefined })
      return
    }
    let cancelled = false
    const set = (s: State) => !cancelled && setState(s)

    ;(async () => {
      const m = await getManager()
      if (!m) return set({ status: 'unconfigured' })

      const signOut = () => void m.signoutRedirect()

      if (window.location.pathname === '/callback') {
        const user = await m.signinCallback()
        const back = sessionStorage.getItem(RETURN_KEY) ?? '/'
        sessionStorage.removeItem(RETURN_KEY)
        window.history.replaceState({}, '', back)
        if (user) return set({ status: 'signedIn', user, signOut })
        throw new Error('no user returned')
      }

      const user = await m.getUser()
      if (user && !user.expired) return set({ status: 'signedIn', user, signOut })

      sessionStorage.setItem(RETURN_KEY, window.location.pathname + window.location.search)
      await m.signinRedirect()
    })().catch((e: unknown) => set({ status: 'error', message: e instanceof Error ? e.message : String(e) }))

    return () => {
      cancelled = true
    }
  }, [])

  const value = useMemo(() => state, [state])
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export const useAuth = () => useContext(AuthContext)
