import { useEffect } from "react";
import { RouterProvider, useRouter } from "./lib/router";
import { SessionProvider, useSession } from "./state/session";
import { ThemeProvider } from "./state/theme";
import { ToastProvider } from "./ds/overlay";
import { LogoMark, PRODUCT_TITLE } from "./ds/brand";
import { ErrorState, Skeleton } from "./ds/feedback";
import LoginPage from "./auth/LoginPage";
import RegisterPage from "./auth/RegisterPage";
import PublicHelpPage from "./auth/PublicHelpPage";
import ChangePasswordPage from "./auth/ChangePasswordPage";
import AdminApp from "./admin/AdminApp";
import PortalApp from "./portal/PortalApp";

function Routes() {
  const { path: full, navigate } = useRouter();
  const { session } = useSession();
  const [path] = full.split("?");

  let want: string | null = null;
  if (!session) {
    if (path !== "/login" && path !== "/register" && path !== "/help") want = "/login";
  } else if (session.mustChangePassword) {
    if (path !== "/change-password") want = "/change-password";
  } else if (session.role === "admin") {
    if (!path.startsWith("/admin")) want = "/admin/dashboard";
  } else {
    if (path === "/help") want = "/portal/help";
    else if (!path.startsWith("/portal") && !path.startsWith("/admin")) want = "/portal/overview";
  }

  useEffect(() => {
    if (want) navigate(want);
  }, [want, navigate]);

  useEffect(() => {
    window.scrollTo(0, 0);
  }, [path]);

  useEffect(() => {
    document.documentElement.lang = "zh-CN";
  }, []);

  if (!session) {
    if (path === "/register") return <RegisterPage />;
    if (path === "/help") return <PublicHelpPage />;
    return <LoginPage />;
  }
  if (session.mustChangePassword) return <ChangePasswordPage />;
  if (want) return null;
  if (session.role === "admin") return <AdminApp path={path} />;
  return <PortalApp path={path} />;
}

function SessionLoading() {
  return (
    <div className="grid min-h-dvh place-items-center bg-canvas px-4">
      <div
        className="w-full max-w-sm rounded-xl border border-line bg-surface p-6 shadow-card"
        aria-busy="true"
        aria-label="正在检查登录状态"
      >
        <div className="mb-5 flex items-center gap-3">
          <LogoMark />
          <div>
            <p className="text-sm font-semibold text-ink">TunnelDeck</p>
            <p className="text-xs text-ink-3">正在检查会话…</p>
          </div>
        </div>
        <div className="space-y-3">
          <Skeleton className="h-4 w-2/3" />
          <Skeleton className="h-9 w-full" />
          <Skeleton className="h-9 w-full" />
        </div>
      </div>
    </div>
  );
}

function SessionRoutes() {
  const { session, status, bootstrapError, retrySession } = useSession();

  useEffect(() => {
    if (status === "loading") {
      document.title = PRODUCT_TITLE;
    } else if (!session) {
      document.title = "TunnelDeck · 您的VPN专业管家";
    } else if (session.role === "admin") {
      document.title = "TunnelDeck · OpenVPN 管理控制台";
    } else {
      document.title = "TunnelDeck · VPN 服务门户";
    }
  }, [status, session]);
  if (status === "loading") return <SessionLoading />;
  if (status === "unavailable") {
    return (
      <div className="grid min-h-dvh place-items-center bg-canvas px-4">
        <div className="w-full max-w-md rounded-xl border border-line bg-surface p-4 shadow-card">
          <ErrorState
            title="暂时无法确认登录状态"
            desc={bootstrapError || "网络连接异常，现有登录状态已被保留。请检查网络后重试。"}
            onRetry={retrySession}
          />
        </div>
      </div>
    );
  }
  return (
    <ToastProvider key={session?.userId ?? "guest"}>
      <Routes />
    </ToastProvider>
  );
}

export default function App() {
  return (
    <ThemeProvider>
      <RouterProvider>
        <SessionProvider>
          <SessionRoutes />
        </SessionProvider>
      </RouterProvider>
    </ThemeProvider>
  );
}
