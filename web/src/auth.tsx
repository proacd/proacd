import { UserManager, WebStorageStateStore, type User } from 'oidc-client-ts'
import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

type State =
  | { status: 'loading' }
  | { status: 'unconfigured' }
  | { status: 'error'; message: string }
  | { status: 'signedOut'; signIn: (username: string, password: string) => Promise<void>; sso?: () => void }
  | { status: 'signedIn'; user: User; signOut: () => void }

interface Config {
  issuer?: string
  clientId?: string
  passwordLogin?: boolean
}

/** A session started with a user name and a password. It lives in the tab, like the OIDC one. */
interface Session {
  token: string
  expiresAt: string
  subject: string
  name?: string
  email?: string
}

/** A failed sign in; the status tells the form what to say. */
export class LoginError extends Error {
  status: number
  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

const AuthContext = createContext<State>({ status: 'loading' })
const RETURN_KEY = 'proacd.return'
const SESSION_KEY = 'proacd.session'
const SIGNED_OUT = 'proacd:signedout'

let configPromise: Promise<Config> | undefined
let manager: Promise<UserManager | null> | undefined

function getConfig(): Promise<Config> {
  configPromise ??= (async () => {
    const res = await fetch('/api/v1/config')
    if (!res.ok) throw new Error(`config: HTTP ${res.status}`)
    return (await res.json()) as Config
  })()
  return configPromise
}

function readSession(): Session | null {
  try {
    const s = JSON.parse(sessionStorage.getItem(SESSION_KEY) ?? 'null') as Session | null
    if (s && Date.parse(s.expiresAt) > Date.now()) return s
  } catch {
    /* a damaged value is the same as none */
  }
  sessionStorage.removeItem(SESSION_KEY)
  return null
}

/** Forgets the password session, for example because the hub refused its token. */
export function endSession() {
  sessionStorage.removeItem(SESSION_KEY)
  window.dispatchEvent(new Event(SIGNED_OUT))
}

/** The user manager, built from what the hub says about its identity provider. */
export function getManager(): Promise<UserManager | null> {
  manager ??= (async () => {
    const cfg = await getConfig()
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

/** Returns a valid token, or asks the user to sign in again. */
export async function idToken(): Promise<string> {
  const session = readSession()
  if (session) return session.token
  const m = await getManager()
  const user = await m?.getUser()
  if (m && user && !user.expired) return user.id_token ?? ''
  if ((await getConfig()).passwordLogin) {
    window.dispatchEvent(new Event(SIGNED_OUT))
    throw new Error('signing in')
  }
  sessionStorage.setItem(RETURN_KEY, window.location.pathname + window.location.search)
  await m?.signinRedirect()
  throw new Error('signing in')
}

async function passwordSignIn(username: string, password: string): Promise<Session> {
  const res = await fetch('/api/v1/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password }),
  })
  const body = (await res.json().catch(() => ({}))) as Partial<Session> & { error?: string }
  if (!res.ok || !body.token || !body.expiresAt || !body.subject) {
    throw new LoginError(res.status, body.error ?? res.statusText)
  }
  const session: Session = { token: body.token, expiresAt: body.expiresAt, subject: body.subject, name: body.name, email: body.email }
  sessionStorage.setItem(SESSION_KEY, JSON.stringify(session))
  return session
}

const asUser = (s: Session) =>
  ({ profile: { sub: s.subject, name: s.name || undefined, email: s.email || undefined } }) as User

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
      const cfg = await getConfig()
      const m = await getManager()
      if (!m && !cfg.passwordLogin) return set({ status: 'unconfigured' })

      const signedOut = (): State => ({
        status: 'signedOut',
        signIn: async (username, password) => {
          const session = await passwordSignIn(username, password)
          set(signedIn(session))
        },
        sso: m
          ? () => {
              sessionStorage.setItem(RETURN_KEY, window.location.pathname + window.location.search)
              void m.signinRedirect()
            }
          : undefined,
      })
      const signedIn = (session: Session): State => ({
        status: 'signedIn',
        user: asUser(session),
        signOut: () => {
          sessionStorage.removeItem(SESSION_KEY)
          set(signedOut())
        },
      })
      window.addEventListener(SIGNED_OUT, () => set(signedOut()))

      if (m && window.location.pathname === '/callback') {
        const user = await m.signinCallback()
        const back = sessionStorage.getItem(RETURN_KEY) ?? '/'
        sessionStorage.removeItem(RETURN_KEY)
        window.history.replaceState({}, '', back)
        if (user) return set({ status: 'signedIn', user, signOut: () => void m.signoutRedirect() })
        throw new Error('no user returned')
      }

      const session = readSession()
      if (session) return set(signedIn(session))

      const user = await m?.getUser()
      if (m && user && !user.expired) return set({ status: 'signedIn', user, signOut: () => void m.signoutRedirect() })

      if (cfg.passwordLogin) return set(signedOut())
      sessionStorage.setItem(RETURN_KEY, window.location.pathname + window.location.search)
      await m?.signinRedirect()
    })().catch((e: unknown) => set({ status: 'error', message: e instanceof Error ? e.message : String(e) }))

    return () => {
      cancelled = true
    }
  }, [])

  const value = useMemo(() => state, [state])
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export const useAuth = () => useContext(AuthContext)
