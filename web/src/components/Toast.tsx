import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from 'react'
import { Icon } from './Icon'

type Notify = (message: string, tone?: 'bad') => void
const ToastContext = createContext<Notify>(() => undefined)

/** Short notices ("Sync requested", or what failed) that go away on their own. */
export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<{ id: number; message: string; tone?: 'bad' }[]>([])
  const notify = useCallback<Notify>((message, tone) => {
    const id = Date.now() + Math.random()
    setItems((all) => [...all, { id, message, tone }])
    // An error stays longer: there is more to read.
    setTimeout(() => setItems((all) => all.filter((i) => i.id !== id)), tone ? 8000 : 4000)
  }, [])
  const value = useMemo(() => notify, [notify])
  return (
    <ToastContext.Provider value={value}>
      {children}
      <div className="toasts" role="status" aria-live="polite">
        {items.map((i) => (
          <div key={i.id} className={`toast${i.tone ? ' toast--bad' : ''}`}>
            <Icon name={i.tone ? 'alert' : 'check'} size={16} />
            {i.message}
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  )
}

export const useToast = () => useContext(ToastContext)
