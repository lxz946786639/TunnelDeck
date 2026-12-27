import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { ApiClientError } from "../api/client";
import {
  changePassword as changePasswordApi,
  currentUser,
  login as loginApi,
  logout as logoutApi,
} from "../api/auth";
import { setUnauthorizedHandler } from "../api/client";
import type { ApiUser } from "../api/types";
import { updateMyProfile } from "../api/portal";

export type Session = {
  userId: string;
  login: string;
  displayName: string;
  role: ApiUser["role"];
  accountType: ApiUser["account_type"];
  source: ApiUser["source"];
  verified: boolean;
  realName: string;
  validUntil?: string;
  mustChangePassword: boolean;
  /** ISO time the user finished/dismissed the portal onboarding guide; empty means not yet. */
  onboardingCompletedAt?: string;
  startedAt: string;
};

export type SessionStatus = "loading" | "authenticated" | "anonymous" | "unavailable";

type LoginResult = { ok: true; session: Session } | { ok: false; error: string };
type Ctx = {
  session: Session | null;
  status: SessionStatus;
  bootstrapError: string;
  retrySession: () => void;
  login: (
    loginName: string,
    password: string,
    captchaId: string,
    captchaText: string,
  ) => Promise<LoginResult>;
  completePasswordChange: (currentPassword?: string, newPassword?: string) => Promise<void>;
  updateDisplayName: (displayName: string) => Promise<void>;
  logout: () => void;
};

const SessionCtx = createContext<Ctx>(null as unknown as Ctx);

function fromApiUser(user: ApiUser): Session {
  return {
    userId: user.id,
    login: user.username,
    displayName: user.display_name,
    role: user.role,
    accountType: user.account_type,
    source: user.source,
    verified: !!user.verified,
    realName: user.real_name || "",
    validUntil: user.valid_until || undefined,
    mustChangePassword: user.must_change_password || user.state === "first_login",
    onboardingCompletedAt: user.onboarding_completed_at || undefined,
    startedAt: new Date().toISOString(),
  };
}

function describeFailure(error: unknown) {
  return error instanceof ApiClientError && error.requestId
    ? `${error.message}（请求编号 ${error.requestId}）`
    : error instanceof Error
      ? error.message
      : "会话检查失败，请稍后重试。";
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const [session, setSession] = useState<Session | null>(null);
  const [status, setStatus] = useState<SessionStatus>("loading");
  const [bootstrapError, setBootstrapError] = useState("");
  const requestVersion = useRef(0);
  const activeController = useRef<AbortController | null>(null);
  const mounted = useRef(true);
  const sessionPresent = useRef(false);

  const checkSession = useCallback(async (initial: boolean) => {
    const version = ++requestVersion.current;
    activeController.current?.abort();
    const controller = new AbortController();
    activeController.current = controller;
    if (initial) setStatus("loading");
    try {
      const user = await currentUser(controller.signal);
      if (!mounted.current || version !== requestVersion.current) return;
      sessionPresent.current = true;
      setSession(fromApiUser(user));
      setBootstrapError("");
      setStatus("authenticated");
    } catch (error) {
      if (!mounted.current || version !== requestVersion.current || controller.signal.aborted)
        return;
      if (error instanceof ApiClientError && error.status === 401) {
        sessionPresent.current = false;
        setSession(null);
        setBootstrapError("");
        setStatus("anonymous");
        return;
      }
      if (initial || !sessionPresent.current) {
        sessionPresent.current = false;
        setSession(null);
        setBootstrapError(describeFailure(error));
        setStatus("unavailable");
      }
    }
  }, []);

  useEffect(() => {
    mounted.current = true;
    setUnauthorizedHandler(() => {
      if (!mounted.current) return;
      requestVersion.current++;
      activeController.current?.abort();
      sessionPresent.current = false;
      setSession(null);
      setBootstrapError("");
      setStatus("anonymous");
    });
    return () => {
      mounted.current = false;
      activeController.current?.abort();
      setUnauthorizedHandler(null);
    };
  }, []);

  useEffect(() => {
    void checkSession(true);
  }, [checkSession]);

  useEffect(() => {
    if (status !== "authenticated") return;
    const verify = () => {
      if (document.visibilityState === "visible") void checkSession(false);
    };
    const timer = window.setInterval(verify, 5 * 60 * 1000);
    window.addEventListener("focus", verify);
    document.addEventListener("visibilitychange", verify);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener("focus", verify);
      document.removeEventListener("visibilitychange", verify);
    };
  }, [checkSession, status]);

  const login = async (
    loginName: string,
    password: string,
    captchaId: string,
    captchaText: string,
  ): Promise<LoginResult> => {
    try {
      const result = await loginApi(loginName, password, captchaId, captchaText);
      const next = fromApiUser(result.user);
      requestVersion.current++;
      setBootstrapError("");
      sessionPresent.current = true;
      setSession(next);
      setStatus("authenticated");
      return { ok: true, session: next };
    } catch (error) {
      return {
        ok: false,
        error:
          error instanceof ApiClientError ? error.message : "登录失败，请检查用户名和密码后重试。",
      };
    }
  };

  const completePasswordChange = async (currentPassword = "", newPassword = "") => {
    if (!session) return;
    await changePasswordApi(currentPassword, newPassword);
    setSession({ ...session, mustChangePassword: false });
  };

  const updateDisplayName = async (displayName: string) => {
    if (!session) return;
    await updateMyProfile({ display_name: displayName });
    setSession({ ...session, displayName });
  };

  const logout = () => {
    requestVersion.current++;
    sessionPresent.current = false;
    setSession(null);
    setStatus("anonymous");
    // 本地会话已同步清空；服务端登出失败（如网络异常）不应产生未处理的 rejection。
    void logoutApi()
      .catch(() => undefined)
      .finally(() => {
        if (mounted.current) setSession(null);
      });
  };

  return (
    <SessionCtx.Provider
      value={{
        session,
        status,
        bootstrapError,
        retrySession: () => void checkSession(true),
        login,
        completePasswordChange,
        updateDisplayName,
        logout,
      }}
    >
      {children}
    </SessionCtx.Provider>
  );
}

export const useSession = () => useContext(SessionCtx);
