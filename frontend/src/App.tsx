import { useEffect } from "react";
import { RouterProvider, useRouter } from "./lib/router";
import { SessionProvider, useSession } from "./state/session";
import { ProtoStateProvider, useProtoState } from "./state/proto";
import { ToastProvider } from "./ds/overlay";
import { PRODUCT_TITLE } from "./ds/brand";
import LoginPage from "./auth/LoginPage";
import ChangePasswordPage from "./auth/ChangePasswordPage";
import AdminApp from "./admin/AdminApp";
import PortalApp from "./portal/PortalApp";

function Routes() {
  const { path: full, navigate } = useRouter();
  const { session } = useSession();
  const { setState } = useProtoState();
  const [path, query] = full.split("?");

  // 期望路径：根据会话决定可访问的路由树
  let want: string | null = null;
  if (!session) {
    if (path !== "/login") want = "/login";
  } else if (session.mustChangePassword) {
    if (path !== "/change-password") want = "/change-password";
  } else if (session.role === "admin") {
    if (!path.startsWith("/admin")) want = "/admin/dashboard";
  } else if (!path.startsWith("/portal") && !path.startsWith("/admin")) {
    want = "/portal/overview";
  }

  useEffect(() => {
    if (want) navigate(want);
  }, [want]);

  // 切换页面时恢复正常数据状态
  useEffect(() => {
    setState("normal");
    window.scrollTo(0, 0);
  }, [path]);

  useEffect(() => {
    document.title = PRODUCT_TITLE;
    document.documentElement.lang = "zh-CN";
  }, []);

  if (!session) {
    return <LoginPage review={query === "switch=1"} />;
  }
  if (session.mustChangePassword) return <ChangePasswordPage />;
  if (want) return null;
  if (session.role === "admin") return <AdminApp path={path} />;
  return <PortalApp path={path} />;
}

function SessionRoutes() {
  const { session } = useSession();
  return (
    <ToastProvider key={session?.userId ?? "guest"}>
      <Routes />
    </ToastProvider>
  );
}

export default function App() {
  return (
    <RouterProvider>
      <SessionProvider>
        <ProtoStateProvider>
          <SessionRoutes />
        </ProtoStateProvider>
      </SessionProvider>
    </RouterProvider>
  );
}
