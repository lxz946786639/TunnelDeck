import { createContext, useContext, useEffect, useState, type ReactNode } from "react"
import { directory, record } from "./system"
import { type Role } from "../data/mock"
import { ApiClientError } from "../api/client"
import { changePassword as changePasswordApi, currentUser, login as loginApi, logout as logoutApi } from "../api/auth"
import type { ApiUser } from "../api/types"

export type Session = {
  userId: string
  login: string
  displayName: string
  role: Role
  mustChangePassword: boolean
  startedAt: string
}

type LoginResult = { ok: true; session: Session } | { ok: false; error: string }
type Ctx = {
  session: Session | null
  login: (loginName: string, password: string) => Promise<LoginResult>
  completePasswordChange: (currentPassword?: string, newPassword?: string) => Promise<void>
  logout: () => void
}

const SessionCtx = createContext<Ctx>(null as unknown as Ctx)
const KEY = "tunneldeck.proto.session"
const DEMO_MODE = import.meta.env.VITE_DEMO_MODE === "true" || (import.meta.env.DEV && import.meta.env.VITE_API_MODE !== "true")

function fromApiUser(user: ApiUser): Session {
  return { userId: user.id, login: user.username, displayName: user.display_name, role: user.role, mustChangePassword: user.must_change_password || user.state === "first_login", startedAt: new Date().toISOString() }
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<Session | null>(null)
  const [demoSession, setDemoSession] = useState<Session | null>(() => {
    if (!DEMO_MODE) return null
    try {
      const raw = sessionStorage.getItem(KEY)
      if (!raw) return null
      const prev = JSON.parse(raw) as Session
      const user = directory.read().find((u) => u.id === prev.userId)
      if (!user || user.role !== prev.role || !["active", "first_login"].includes(user.status) || (user.expiresAt && Date.parse(user.expiresAt) <= Date.now()) || (user.revokedAt && user.revokedAt >= prev.startedAt)) return null
      return { ...prev, mustChangePassword: user.status === "first_login" }
    } catch { return null }
  })

  useEffect(() => {
    if (DEMO_MODE) { setSession(demoSession); return }
    let cancelled = false
    currentUser().then((user) => { if (!cancelled) setSession(fromApiUser(user)) }).catch(() => { if (!cancelled) setSession(null) })
    return () => { cancelled = true }
  }, [demoSession])

  const persistDemo = (value: Session | null) => {
    setDemoSession(value)
    if (value) sessionStorage.setItem(KEY, JSON.stringify(value))
    else sessionStorage.removeItem(KEY)
  }

  const login = async (loginName: string, password: string): Promise<LoginResult> => {
    if (DEMO_MODE) {
      const user = directory.read().find((x) => x.login === loginName.trim())
      if (!user || !password.trim() || (user.expiresAt && Date.parse(user.expiresAt) <= Date.now()) || !["active", "first_login"].includes(user.status)) {
        record("未验证身份", "登录", "本地账号", "身份验证未通过", "失败", "登录页")
        return { ok: false, error: "登录失败，请检查用户名和密码后重试。" }
      }
      const next: Session = { userId: user.id, login: user.login, displayName: user.displayName, role: user.role, mustChangePassword: user.status === "first_login", startedAt: new Date().toISOString() }
      directory.set((xs) => xs.map((x) => (x.id === user.id ? { ...x, lastLoginAt: next.startedAt } : x)))
      record(user.login, "登录", user.login, next.mustChangePassword ? "等待首次改密" : "进入角色工作区", "成功", "登录页")
      persistDemo(next)
      return { ok: true, session: next }
    }
    try {
      const result = await loginApi(loginName, password)
      const next = fromApiUser(result.user)
      setSession(next)
      return { ok: true, session: next }
    } catch (error) {
      return { ok: false, error: error instanceof ApiClientError ? error.message : "登录失败，请检查用户名和密码后重试。" }
    }
  }

  const completePasswordChange = async (currentPassword = "", newPassword = "") => {
    if (!session) return
    if (DEMO_MODE) {
      directory.set((xs) => xs.map((x) => (x.id === session.userId ? { ...x, status: "active" } : x)))
      record(session.login, "首次改密", session.login, "待首次改密 → 正常", "成功", "登录页")
      persistDemo({ ...session, mustChangePassword: false })
      return
    }
    await changePasswordApi(currentPassword, newPassword)
    setSession({ ...session, mustChangePassword: false })
  }

  const logout = () => {
    if (DEMO_MODE) { persistDemo(null); return }
    void logoutApi().finally(() => setSession(null))
  }

  const activeSession = DEMO_MODE ? demoSession : session
  return <SessionCtx.Provider value={{ session: activeSession, login, completePasswordChange, logout }}>{children}</SessionCtx.Provider>
}

export const useSession = () => useContext(SessionCtx)
