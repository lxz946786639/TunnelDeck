import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { directory, record } from "./system";
import { type Role } from "../data/mock";

export type Session = {
  userId: string;
  login: string;
  displayName: string;
  role: Role;
  mustChangePassword: boolean;
  /** 仅原型：用于提示本次会话起点 */
  startedAt: string;
};

type LoginResult = { ok: true; session: Session } | { ok: false; error: string };

type Ctx = {
  session: Session | null;
  login: (loginName: string, password: string) => LoginResult;
  completePasswordChange: () => void;
  logout: () => void;
};

const SessionCtx = createContext<Ctx>(null as unknown as Ctx);
const KEY = "tunneldeck.proto.session";

export function SessionProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<Session | null>(() => {
    try {
      const raw = sessionStorage.getItem(KEY);
      if (!raw) return null;
      const prev = JSON.parse(raw) as Session;
      const user = directory.read().find((u) => u.id === prev.userId);
      if (
        !user ||
        user.role !== prev.role ||
        !["active", "first_login"].includes(user.status) ||
        (user.expiresAt && Date.parse(user.expiresAt) <= Date.now()) ||
        (user.revokedAt && user.revokedAt >= prev.startedAt)
      )
        return null;
      return { ...prev, mustChangePassword: user.status === "first_login" };
    } catch {
      return null;
    }
  });
  const persist = (s: Session | null) => {
    setSession(s);
    if (s) sessionStorage.setItem(KEY, JSON.stringify(s));
    else sessionStorage.removeItem(KEY);
  };

  const current = directory.useRows().find((u) => u.id === session?.userId);
  useEffect(() => {
    if (!session) return;
    const verify = () => {
      if (
        !current ||
        current.role !== session.role ||
        !["active", "first_login"].includes(current.status) ||
        (current.expiresAt && Date.parse(current.expiresAt) <= Date.now()) ||
        (current.revokedAt && current.revokedAt >= session.startedAt)
      )
        persist(null);
    };
    verify();
    if (current?.expiresAt) {
      const timer = setInterval(verify, 1000);
      return () => clearInterval(timer);
    }
  }, [session, current]);
  const login = (loginName: string, password: string): LoginResult => {
    const u = directory.read().find((x) => x.login === loginName.trim());
    // 原型不校验真实凭据；对不存在的账号统一返回模糊错误，避免账号枚举
    if (
      !u ||
      !password.trim() ||
      (u.expiresAt && Date.parse(u.expiresAt) <= Date.now()) ||
      !["active", "first_login"].includes(u.status)
    ) {
      record("未验证身份", "登录", "本地账号", "身份验证未通过", "失败", "登录页");
      return { ok: false, error: "登录失败，请检查用户名和密码后重试。" };
    }
    const s: Session = {
      userId: u.id,
      login: u.login,
      displayName: u.displayName,
      role: u.role,
      mustChangePassword: u.status === "first_login",
      startedAt: new Date().toISOString(),
    };
    directory.set((xs) => xs.map((x) => (x.id === u.id ? { ...x, lastLoginAt: s.startedAt } : x)));
    record(
      u.login,
      "登录",
      u.login,
      s.mustChangePassword ? "等待首次改密" : "进入角色工作区",
      "成功",
      "登录页",
    );
    persist(s);
    return { ok: true, session: s };
  };

  return (
    <SessionCtx.Provider
      value={{
        session,
        login,
        completePasswordChange: () => {
          if (session) {
            directory.set((xs) =>
              xs.map((x) => (x.id === session.userId ? { ...x, status: "active" } : x)),
            );
            record(session.login, "首次改密", session.login, "待首次改密 → 正常", "成功", "登录页");
            persist({ ...session, mustChangePassword: false });
          }
        },
        logout: () => persist(null),
      }}
    >
      {children}
    </SessionCtx.Provider>
  );
}

export const useSession = () => useContext(SessionCtx);
