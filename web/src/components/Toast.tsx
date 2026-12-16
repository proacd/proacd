import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from 'react'
import { Icon } from './Icon'

type Notify = (message: string) => void
const ToastContext = createContext<Notify>(() => undefined)

/** Short confirmations ("Sync requested") that go away on their own. */
export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<{ id: number; message: string }[]>([])
  const notify = useCallback<Notify>((message) => {
    const id = Date.now() + Math.random()
    setItems((all) => [...all, { id, message }])
    setTimeout(() => setItems((all) => all.filter((i) => i.id !== id)), 4000)
  }, [])
  const value = useMemo(() => notify, [notify])
  return (
    <ToastContext.Provider value={value}>
      {children}
      <div className="toasts" role="status" aria-live="polite">
        {items.map((i) => (
          <div key={i.id} className="toast">
            <Icon name="check" size={16} />
            {i.message}
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  )
}

export const useToast = () => useContext(ToastContext)
