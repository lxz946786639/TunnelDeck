import Alerts from "./pages/Alerts";
import Operations from "./pages/Operations";
import ConfigStore from "./ConfigStore";
import Configuration from "./pages/Configuration";
import Connections from "./pages/Connections";
import Dashboard from "./pages/Dashboard";
import Users from "./pages/Users";
import Devices from "./pages/Devices";
import { Inventory } from "./Inventory";
import DesignSystem from "./pages/DesignSystem";
import System from "./pages/System";
import AdminShell from "./AdminShell";
import type { Crumb } from "../ds/Breadcrumbs";
import { adminNav } from "./nav";
import { OpsProvider } from "../state/ops";
import { ForbiddenState } from "../ds/feedback";
import { Button } from "../ds/primitives";
import { useRouter } from "../lib/router";

/** 管理控制台路由树。仅在会话角色为 admin 时挂载。 */
export default function AdminApp({ path }: { path: string }) {
  const { navigate, path: fullPath } = useRouter();
  const item = adminNav.find((n) => path === n.path);
  let crumbs: Crumb[];
  let page;
  if (path.startsWith("/admin/design")) {
    crumbs = [{ label: "组件规范（原型）" }];
    page = <DesignSystem />;
  } else if (item) {
    crumbs = [{ label: item.label, to: item.path }];
    page =
      item.path === "/admin/dashboard" ? (
        <Dashboard />
      ) : item.path === "/admin/users" ? (
        <Users />
      ) : item.path === "/admin/connections" ? (
        <Connections />
      ) : item.path === "/admin/devices" ? (
        <Devices />
      ) : item.path === "/admin/alerts" ? (
        <Alerts />
      ) : item.path === "/admin/ops" ? (
        <Operations />
      ) : item.path === "/admin/network" || item.path === "/admin/service" ? (
        <Configuration service={item.path === "/admin/service"} />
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
        <ConfigStore>
          <AdminShell crumbs={crumbs}>
            <div key={fullPath}>{page}</div>
          </AdminShell>
        </ConfigStore>
      </Inventory>
    </OpsProvider>
  );
}
