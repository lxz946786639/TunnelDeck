import { lazy, Suspense, useEffect } from "react";
import Contact from "./Contact";
import { PortalOnboardingProvider } from "./Onboarding";
import PortalShell from "./PortalShell";
import { PortalStoreProvider } from "./store";
import { ForbiddenState, LoadingBlock } from "../ds/feedback";
import { Button } from "../ds/primitives";
import { useRouter } from "../lib/router";
import { useSession } from "../state/session";

const Security = lazy(() => import("./pages/Security"));
const Overview = lazy(() => import("./pages/Overview"));
const CertificateAssets = lazy(() => import("./pages/CertificateAssets"));
const History = lazy(() => import("./pages/History"));
const Help = lazy(() => import("./pages/Help"));

/**
 * “我的 VPN”门户路由树。独立于管理控制台：不挂载管理导航、任务中心、
 * 全局数据或审计，只通过 portalApi 读取本人数据。
 */
export default function PortalApp({ path }: { path: string }) {
  const { session } = useSession();
  const { navigate } = useRouter();
  // 「我的申请」已合并进「我的证书」弹窗，旧地址直接重定向。
  useEffect(() => {
    if (path.startsWith("/portal/requests")) navigate("/portal/certificates");
  }, [path, navigate]);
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
  else if (path === "/portal/security") page = <Security />;
  else if (path.startsWith("/portal/requests")) page = <LoadingBlock rows={6} label="正在跳转…" />;
  else if (path === "/portal/certificates" || path.startsWith("/portal/certificates/"))
    page = <CertificateAssets key={path} id={path.slice("/portal/certificates/".length)} />;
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
  if (path.startsWith("/admin")) {
    return (
      <PortalShell>
        <Suspense fallback={<LoadingBlock rows={6} label="正在加载页面…" />}>{page}</Suspense>
      </PortalShell>
    );
  }
  return (
    <PortalStoreProvider session={session!}>
      <PortalOnboardingProvider>
        <PortalShell>
          <Suspense fallback={<LoadingBlock rows={6} label="正在加载页面…" />}>{page}</Suspense>
        </PortalShell>
      </PortalOnboardingProvider>
    </PortalStoreProvider>
  );
}
