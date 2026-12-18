import { useLayer } from "../ds/overlay";
import { useState, useEffect, type ReactNode } from "react";
import { Bell, Menu, X, ListChecks, Palette } from "lucide-react";
import { adminNav } from "./nav";
import TaskCenter from "./TaskCenter";
import { Link, useRouter } from "../lib/router";
import { ProductName, PRODUCT_TITLE } from "../ds/brand";
import { cx } from "../ds/cx";
import { DemoBadge } from "../ds/status";
import { ProtoStateSwitcher } from "../state/proto";
import { TERMINAL, useOps } from "../state/ops";
import { useConfig } from "./ConfigStore";
import UserMenu from "../shared/UserMenu";

import Breadcrumbs, { type Crumb } from "../ds/Breadcrumbs";

export default function AdminShell({ crumbs, children }: { crumbs: Crumb[]; children: ReactNode }) {
  const { path } = useRouter();
  const [expanded, setExpanded] = useState(false);
  useEffect(() => {
    setExpanded(false);
  }, [path]);
  const sidebar = useLayer<HTMLElement>(expanded, () => setExpanded(false));
  const groups = Array.from(new Set(adminNav.map((n) => n.group)));
  const { alerts } = useConfig();
  const openAlerts = alerts.filter((a) => ["待确认", "重新打开"].includes(a.status)).length;

  return (
    <div className="min-h-screen bg-canvas">
      {expanded && (
        <button
          className="fixed inset-0 z-30 bg-ink/35 lg:hidden"
          aria-label="收起侧栏"
          onClick={() => setExpanded(false)}
        />
      )}
      <aside
        id="admin-nav"
        ref={sidebar}
        className={cx(
          "fixed inset-y-0 left-0 z-40 w-[232px] flex-col bg-sidebar lg:flex",
          expanded ? "flex" : "hidden",
        )}
        onClick={(e) => {
          if ((e.target as Element).closest("a")) setExpanded(false);
        }}
      >
        <div className="flex h-14 items-center border-b border-white/8 px-4">
          <ProductName dark />
          <button
            className="ml-auto p-1 text-white lg:hidden"
            aria-label="关闭导航"
            onClick={() => setExpanded(false)}
          >
            <X size={18} />
          </button>
        </div>
        <nav className="flex-1 overflow-y-auto px-2.5 py-3" aria-label="管理导航">
          {groups.map((g) => (
            <div key={g} className="mb-3">
              <p className="px-2.5 pb-1 text-[11px] font-medium tracking-wide text-white/35">{g}</p>
              <ul className="space-y-0.5">
                {adminNav
                  .filter((n) => n.group === g)
                  .map((n) => {
                    const active = path.startsWith(n.path);
                    const Icon = n.icon;
                    return (
                      <li key={n.path}>
                        <Link
                          to={n.path}
                          className={cx(
                            "flex h-9 items-center gap-2.5 rounded-md px-2.5 text-[13.5px] transition-colors",
                            active
                              ? "bg-brand text-white"
                              : "text-sidebar-ink hover:bg-sidebar-2 hover:text-white",
                          )}
                        >
                          <Icon className="size-4 shrink-0" />
                          <span className="flex-1">{n.label}</span>
                          {n.path === "/admin/alerts" && openAlerts > 0 && (
                            <span
                              className={cx(
                                "rounded-full px-1.5 text-[11px] font-medium leading-[18px]",
                                active ? "bg-white/20" : "bg-bad text-white",
                              )}
                            >
                              {openAlerts}
                            </span>
                          )}
                        </Link>
                      </li>
                    );
                  })}
              </ul>
            </div>
          ))}
        </nav>
        <div className="border-t border-white/8 px-4 py-3">
          <Link
            to="/admin/design"
            className={cx(
              "mb-2 flex items-center gap-2 text-xs hover:text-white",
              path.startsWith("/admin/design") ? "text-white" : "text-sidebar-ink",
            )}
          >
            <Palette className="size-3.5" />
            组件规范（原型）
          </Link>
          <p className="text-[11px] leading-relaxed text-white/35">
            演示数据 · 北京时间 UTC+08:00
            <br />
            不连接生产环境
          </p>
        </div>
      </aside>

      <div className="lg:pl-[232px]">
        <header className="sticky top-0 z-20 flex min-h-16 items-center justify-between gap-2 border-b border-line bg-surface px-4 sm:px-6">
          <div className="flex min-w-0 items-center gap-2">
            <button
              aria-label="展开导航"
              aria-controls="admin-nav"
              aria-expanded={expanded}
              className="p-1 lg:hidden"
              onClick={() => setExpanded(true)}
            >
              <Menu size={20} />
            </button>
            <div className="min-w-0">
              <p className="truncate text-xs text-ink-2">{PRODUCT_TITLE}</p>
              <Breadcrumbs items={crumbs} />
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-1 sm:gap-2">
            <DemoBadge />
            <div className="hidden xl:block">
              <ProtoStateSwitcher />
            </div>
            <TaskButton />
            <Link
              to="/admin/alerts"
              className="relative inline-flex size-8 items-center justify-center rounded-md text-ink-2 hover:bg-unk-soft hover:text-ink"
            >
              <Bell className="size-4" />
              <span className="sr-only">告警中心，{openAlerts} 条未处理</span>
              {openAlerts > 0 && (
                <span className="absolute -right-0.5 -top-0.5 min-w-4 rounded-full bg-bad px-1 text-center text-[10px] font-semibold leading-4 text-white">
                  {openAlerts}
                </span>
              )}
            </Link>
            <div className="mx-1 h-5 w-px bg-line" />
            <UserMenu compact />
          </div>
        </header>
        <main className="overflow-x-auto px-4 py-5 sm:px-6">{children}</main>
      </div>
      <TaskCenter />
    </div>
  );
}

function TaskButton() {
  const { ops, setCenterOpen } = useOps();
  const running = ops.filter((o) => !TERMINAL.includes(o.status)).length;
  const manual = ops.filter((o) => o.status === "manual_recovery_required").length;
  return (
    <button
      onClick={() => setCenterOpen(true)}
      aria-label="任务中心"
      className="inline-flex h-8 items-center gap-1.5 rounded-md px-1 sm:px-2.5 text-sm text-ink-2 hover:bg-unk-soft hover:text-ink"
    >
      <ListChecks className="size-4" />
      <span className="hidden sm:inline">任务</span>
      {running > 0 && (
        <span className="hidden lg:inline rounded-full bg-brand-soft px-1.5 text-[11px] font-medium leading-[18px] text-brand">
          {running} 进行中
        </span>
      )}
      {manual > 0 && (
        <span className="hidden lg:inline rounded-full bg-bad-soft px-1.5 text-[11px] font-medium leading-[18px] text-bad">
          {manual} 需恢复
        </span>
      )}
    </button>
  );
}
