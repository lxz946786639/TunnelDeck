import Security from "./pages/Security";
import Contact from "./Contact";
import PortalShell from "./PortalShell";
import Overview from "./pages/Overview";
import Devices from "./pages/Devices";
import Requests from "./pages/Requests";
import History from "./pages/History";
import Help from "./pages/Help";
import { PortalStoreProvider } from "./store";
import { ForbiddenState } from "../ds/feedback";
import { Button } from "../ds/primitives";
import { useRouter } from "../lib/router";
import { useSession } from "../state/session";

/**
 * “我的 VPN”门户路由树。独立于管理控制台：不挂载管理导航、任务中心、
 * 全局数据或审计，只通过 portalApi 读取本人数据。
 */
export default function PortalApp({ path }: { path: string }) {
  const { session } = useSession();
  const { navigate } = useRouter();
  let page;
  if (path.startsWith("/admin")) {
    page = (
      <ForbiddenState
        title="权限不足"
        desc="你的账号角色为普通用户，无法访问管理控制台。如需管理权限，请联系系统管理员。"
        action={
          <div className="flex items-center gap-3">
            <Contact />
            <Button variant="primary" onClick={() => navigate("/portal/overview")}>
              返回我的 VPN
            </Button>
          </div>
        }
      />
    );
  } else if (path.startsWith("/portal/overview")) page = <Overview />;
  else if (path.startsWith("/portal/requests")) page = <Requests />;
  else if (path === "/portal/security") page = <Security />;
  else if (path === "/portal/devices" || path.startsWith("/portal/devices/"))
    page = <Devices key={path} id={path.slice("/portal/devices/".length)} />;
  else if (path.startsWith("/portal/history")) page = <History />;
  else if (path.startsWith("/portal/help")) page = <Help />;
  else
    page = (
      <ForbiddenState
        title="页面不存在"
        desc="你访问的地址不存在。"
        action={<Button onClick={() => navigate("/portal/overview")}>返回概览</Button>}
      />
    );
  return (
    <PortalStoreProvider session={session!}>
      <PortalShell>{page}</PortalShell>
    </PortalStoreProvider>
  );
}
