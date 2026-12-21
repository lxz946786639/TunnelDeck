import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react"
import { listNotifications, markNotificationsRead } from "../../api/admin"
import type { ApiNotification } from "../../api/types"

type NotificationsValue = {
  items: ApiNotification[]
  unreadCount: number
  loading: boolean
  error: string
  refresh: () => Promise<void>
  markRead: (key: string) => Promise<void>
  markAllRead: () => Promise<void>
}

const Ctx = createContext<NotificationsValue | null>(null)

export function NotificationsProvider({ children, onChanged }: { children: ReactNode; onChanged?: () => void }) {
  const [items, setItems] = useState<ApiNotification[]>([])
  const [unreadCount, setUnreadCount] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState("")
  const mounted = useRef(true)
  const changed = useRef(onChanged)
  changed.current = onChanged

  const refresh = async () => {
    try {
      const result = await listNotifications()
      if (!mounted.current) return
      setItems(result.items)
      setUnreadCount(result.unread_count)
      setError("")
    } catch (cause) {
      if (!mounted.current) return
      setError(cause instanceof Error ? cause.message : "通知读取失败")
    } finally {
      if (mounted.current) setLoading(false)
    }
  }

  useEffect(() => {
    mounted.current = true
    void refresh()
    const source = new EventSource("/api/v1/notifications/stream", { withCredentials: true })
    source.addEventListener("notifications", () => void refresh())
    const timer = window.setInterval(() => void refresh(), 60000)
    return () => {
      mounted.current = false
      source.close()
      window.clearInterval(timer)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const markRead = async (key: string) => {
    if (!key) return
    setItems((current) =>
      current.map((item) => (item.key === key && !item.read_at ? { ...item, read_at: new Date().toISOString() } : item)),
    )
    setUnreadCount((current) => Math.max(0, current - 1))
    try {
      await markNotificationsRead(key)
      changed.current?.()
    } catch {
      void refresh()
    }
  }

  const markAllRead = async () => {
    setItems((current) => current.map((item) => (item.read_at ? item : { ...item, read_at: new Date().toISOString() })))
    setUnreadCount(0)
    try {
      await markNotificationsRead()
      changed.current?.()
    } catch {
      void refresh()
    }
  }

  return (
    <Ctx.Provider value={{ items, unreadCount, loading, error, refresh, markRead, markAllRead }}>
      {children}
    </Ctx.Provider>
  )
}

export const useNotifications = () => useContext(Ctx)!