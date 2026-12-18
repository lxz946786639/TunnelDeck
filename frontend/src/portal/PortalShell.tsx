import type { ReactNode } from "react";
import { ShieldCheck, Activity, House, LifeBuoy, MonitorSmartphone } from "lucide-react";
import { Link, useRouter } from "../lib/router";
import { LogoMark } from "../ds/brand";
import { cx } from "../ds/cx";
import { DemoBadge } from "../ds/status";
import { ProtoStateSwitcher } from "../state/proto";
import UserMenu from "../shared/UserMenu";

export const portalNav = [
  { path: "/portal/overview", label: "概览", icon: House },
  { path: "/portal/devices", label: "我的设备", icon: MonitorSmartphone },
  { path: "/portal/history", label: "连接与流量", icon: Activity },
  { path: "/portal/help", label: "客户端与帮助", icon: LifeBuoy },
  { path: "/portal/security", label: "个人安全", icon: ShieldCheck },
];

export default function PortalShell({ children }: { children: ReactNode }) {
  const { path } = useRouter();
  return (
    <div className="min-h-screen bg-canvas pb-20 lg:pb-0">
      <header className="sticky top-0 z-20 border-b border-line bg-surface">
        <div className="mx-auto flex h-14 max-w-[1120px] items-center gap-3 px-4 lg:px-6">
          <div className="flex min-w-0 items-center gap-2.5">
            <LogoMark />
            <div className="min-w-0 leading-tight">
              <p className="truncate text-[15px] font-semibold">我的 VPN</p>
              <p className="hidden truncate text-[11px] text-ink-3 lg:block">
                TunnelDeck · OpenVPN 管理控制台
              </p>
            </div>
          </div>
          <nav className="hidden h-full items-stretch gap-1 lg:flex" aria-label="门户导航">
            {portalNav.map((n) => {
              const active = path.startsWith(n.path);
              return (
                <Link
                  key={n.path}
                  to={n.path}
                  className={cx(
                    "flex items-center border-b-2 px-2 whitespace-nowrap text-sm transition-colors",
                    active
                      ? "border-brand font-medium text-brand"
                      : "border-transparent text-ink-2 hover:text-ink",
                  )}
                >
                  {n.label}
                </Link>
              );
            })}
          </nav>
          <div className="ml-auto flex items-center gap-2">
            <span className="inline-flex">
              <DemoBadge />
            </span>
            <span className="hidden 2xl:block">
              <ProtoStateSwitcher />
            </span>
            <UserMenu compact />
          </div>
        </div>
      </header>
      <main className="mx-auto max-w-[1120px] px-4 py-5 lg:px-6 lg:py-6">{children}</main>
      <nav
        className="fixed inset-x-0 bottom-0 z-20 grid grid-cols-5 border-t border-line bg-surface pb-[env(safe-area-inset-bottom)] lg:hidden"
        aria-label="门户导航"
      >
        {portalNav.map((n) => {
          const active = path.startsWith(n.path);
          const Icon = n.icon;
          return (
            <Link
              key={n.path}
              to={n.path}
              className={cx(
                "flex flex-col items-center justify-center gap-0.5 py-2 text-[10px] min-[360px]:text-[11px]",
                active ? "text-brand" : "text-ink-3",
              )}
            >
              <Icon className="size-5" />
              {n.label}
            </Link>
          );
        })}
      </nav>
    </div>
  );
}
