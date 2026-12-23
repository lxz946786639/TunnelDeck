import { lazy, Suspense, useEffect } from "react";
import ConfigStore from "./ConfigStore";
import ClientEndpointPage from "./pages/ClientEndpoint";
import { Inventory } from "./Inventory";
import AdminShell from "./AdminShell";
import type { Crumb } from "../ds/Breadcrumbs";
import { adminNav } from "./nav";
import { OpsProvider } from "../state/ops";
import { useInventory } from "./Inventory";
import { NotificationsProvider } from "./state/notifications";
import { ForbiddenState, LoadingBlock } from "../ds/feedback";
import { Button } from "../ds/primitives";
import { useRouter } from "../lib/router";
import { legacyAdminRedirect } from "./legacyRoutes";

const Dashboard = lazy(() => import("./pages/Dashboard"));
const Alerts = lazy(() => import("./pages/Alerts"));
const Notifications = lazy(() => import("./pages/Notifications"));
const Operations = lazy(() => import("./pages/Operations"));
const Network = lazy(() => import("./pages/Network"));
const ServiceConfig = lazy(() => import("./pages/ServiceConfig"));
const Connections = lazy(() => import("./pages/Connections"));
const Users = lazy(() => import("./pages/Users"));
const Trash = lazy(() => import("./pages/Trash"));
const CertificateAssets = lazy(() => import("./pages/CertificateAssets"));
const DesignSystem = lazy(() => import("./pages/DesignSystem"));
const System = lazy(() => import("./pages/System"));

/** Lets the notification SSE stream refresh certificate data without provider cycles. */
function NotificationRefreshBridge({ children }: { children: React.ReactNode }) {
  const { refresh } = useInventory();
  return <NotificationsProvider onChanged={refresh}>{children}</NotificationsProvider>;
}

/** 管理控制台路由树。仅在会话角色为 admin 时挂载。 */
export default function AdminApp({ path }: { path: string }) {
  const { navigate, path: fullPath } = useRouter();
  const legacyRedirect = legacyAdminRedirect(fullPath);
  useEffect(() => {
    if (legacyRedirect) navigate(legacyRedirect);
  }, [legacyRedirect, navigate]);
  const item = adminNav.find((n) => path === n.path);
  let crumbs: Crumb[];
  let page;
  if (path.startsWith("/admin/design")) {
    crumbs = [{ label: "组件规范" }];
    page = <DesignSystem />;
  } else if (legacyRedirect) {
    crumbs = [{ label: "用户管理", to: "/admin/users" }];
    page = <LoadingBlock rows={4} label="正在跳转到用户管理…" />;
  } else if (item) {
    crumbs = [{ label: item.label, to: item.path }];
    page =
      item.path === "/admin/dashboard" ? (
        <Dashboard />
      ) : item.path === "/admin/users" ? (
        <Users />
      ) : item.path === "/admin/trash" ? (
        <Trash />
      ) : item.path === "/admin/connections" ? (
        <Connections />
      ) : item.path === "/admin/certificates" ? (
        <CertificateAssets />
      ) : item.path === "/admin/alerts" ? (
        <Alerts />
      ) : item.path === "/admin/notifications" ? (
        <Notifications />
      ) : item.path === "/admin/ops" ? (
        <Operations />
      ) : item.path === "/admin/network" ? (
        <Network />
      ) : item.path === "/admin/service" ? (
        <ServiceConfig />
      ) : item.path === "/admin/client-endpoint" ? (
        <ClientEndpointPage />
      ) : (
        <System />
      );
  } else {
    crumbs = [{ label: "页面不存在" }];
    page = (
      <ForbiddenState
        title="页面不存在"
        desc="你访问的地址不存在或已被移除。"
        action={<Button onClick={() => navigate("/admin/dashboard")}>返回工作台</Button>}
      />
    );
  }
  return (
    <OpsProvider>
      <Inventory>
        <NotificationRefreshBridge>
          <ConfigStore>
            <AdminShell crumbs={crumbs}>
              <Suspense fallback={<LoadingBlock rows={6} label="正在加载页面…" />}>
                <div key={fullPath}>{page}</div>
              </Suspense>
            </AdminShell>
          </ConfigStore>
        </NotificationRefreshBridge>
      </Inventory>
    </OpsProvider>
  );
}
