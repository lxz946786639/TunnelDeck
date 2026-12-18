import { createContext, useContext, useEffect, useState, type ReactNode } from "react"
import { ApiClientError } from "../api/client"
import { changePassword as changePasswordApi, currentUser, login as loginApi, logout as logoutApi } from "../api/auth"
import type { ApiUser } from "../api/types"

export type Session = {
  userId: string
  login: string
  displayName: string
  role: ApiUser["role"]
  accountType: ApiUser["account_type"]
  validUntil?: string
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

function fromApiUser(user: ApiUser): Session {
  return {
    userId: user.id,
    login: user.username,
    displayName: user.display_name,
    role: user.role,
    accountType: user.account_type,
    validUntil: user.valid_until || undefined,
    mustChangePassword: user.must_change_password || user.state === "first_login",
    startedAt: new Date().toISOString(),
  }
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<Session | null>(null)

  useEffect(() => {
    let cancelled = false
    currentUser()
      .then((user) => {
        if (!cancelled) setSession(fromApiUser(user))
      })
      .catch(() => {
        if (!cancelled) setSession(null)
      })
    return () => {
      cancelled = true
    }
  }, [])

  const login = async (loginName: string, password: string): Promise<LoginResult> => {
    try {
      const result = await loginApi(loginName, password)
      const next = fromApiUser(result.user)
      setSession(next)
      return { ok: true, session: next }
    } catch (error) {
      return {
        ok: false,
        error: error instanceof ApiClientError ? error.message : "登录失败，请检查用户名和密码后重试。",
      }
    }
  }

  const completePasswordChange = async (currentPassword = "", newPassword = "") => {
    if (!session) return
    await changePasswordApi(currentPassword, newPassword)
    setSession({ ...session, mustChangePassword: false })
  }

  const logout = () => {
    void logoutApi().finally(() => setSession(null))
  }

  return (
    <SessionCtx.Provider value={{ session, login, completePasswordChange, logout }}>
      {children}
    </SessionCtx.Provider>
  )
}

export const useSession = () => useContext(SessionCtx)
