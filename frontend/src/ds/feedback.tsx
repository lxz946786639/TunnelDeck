import type { ReactNode } from "react";
import {
  CircleAlert,
  CircleCheck,
  Inbox,
  Info,
  Lock,
  RefreshCw,
  ShieldAlert,
  TriangleAlert,
} from "lucide-react";
import { cx } from "./cx";
import { Button } from "./primitives";

export function EmptyState({
  icon,
  title = "暂无数据",
  desc,
  action,
  compact,
}: {
  icon?: ReactNode;
  title?: string;
  desc?: ReactNode;
  action?: ReactNode;
  compact?: boolean;
}) {
  return (
    <div
      className={cx(
        "flex flex-col items-center justify-center text-center",
        compact ? "py-8" : "py-14",
      )}
    >
      <div className="mb-3 flex size-11 items-center justify-center rounded-full bg-unk-soft text-ink-3">
        {icon ?? <Inbox className="size-5" />}
      </div>
      <p className="text-sm font-medium text-ink">{title}</p>
      {desc && <p className="mt-1 max-w-sm text-xs text-ink-3">{desc}</p>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}

/** 请求失败：只展示安全的错误摘要和请求编号，不回显密钥、命令或路径。 */
export function ErrorState({
  title = "数据加载失败",
  desc = "服务暂时无法返回数据。界面未显示任何旧数据，请稍后重试。",
  requestId,
  onRetry,
  compact,
}: {
  title?: string;
  desc?: ReactNode;
  requestId?: string;
  onRetry?: () => void;
  compact?: boolean;
}) {
  return (
    <div
      className={cx(
        "flex flex-col items-center justify-center text-center",
        compact ? "py-8" : "py-14",
      )}
    >
      <div className="mb-3 flex size-11 items-center justify-center rounded-full bg-bad-soft text-bad">
        <CircleAlert className="size-5" />
      </div>
      <p className="text-sm font-medium text-ink">{title}</p>
      <p className="mt-1 max-w-sm text-xs text-ink-3">{desc}</p>
      {requestId && (
        <p className="mt-1 text-xs text-ink-3">
          请求编号 <span className="font-mono">{requestId}</span>（联系管理员时提供）
        </p>
      )}
      {onRetry && (
        <Button
          className="mt-4"
          size="sm"
          icon={<RefreshCw className="size-3.5" />}
          onClick={onRetry}
        >
          重试
        </Button>
      )}
    </div>
  );
}

export function ForbiddenState({
  title = "权限不足",
  desc,
  action,
}: {
  title?: string;
  desc?: ReactNode;
  action?: ReactNode;
}) {
  return (
    <div className="flex flex-col items-center justify-center py-20 text-center">
      <div className="mb-4 flex size-14 items-center justify-center rounded-full bg-unk-soft text-ink-2">
        <Lock className="size-6" />
      </div>
      <p className="text-base font-semibold text-ink">{title}</p>
      <p className="mt-1.5 max-w-md text-sm text-ink-2">
        {desc ?? "当前账号没有访问此页面的权限。如需访问，请联系系统管理员。"}
      </p>
      {action && <div className="mt-5">{action}</div>}
    </div>
  );
}

export function Skeleton({ className }: { className?: string }) {
  return <div className={cx("animate-shimmer rounded bg-line", className)} />;
}

export function LoadingBlock({ rows = 4, label = "正在加载…" }: { rows?: number; label?: string }) {
  return (
    <div className="space-y-3 p-4" aria-busy="true" aria-label={label}>
      {Array.from({ length: rows }).map((_, i) => (
        <div key={i} className="flex items-center gap-3">
          <Skeleton className="h-3.5 w-24" />
          <Skeleton className="h-3.5 flex-1" />
          <Skeleton className="h-3.5 w-16" />
        </div>
      ))}
      <span className="sr-only">{label}</span>
    </div>
  );
}

type BannerTone = "info" | "warn" | "bad" | "ok" | "neutral";
const bannerCls: Record<BannerTone, string> = {
  info: "border-brand-line bg-brand-soft text-ink",
  warn: "border-warn-line bg-warn-soft text-ink",
  bad: "border-bad-line bg-bad-soft text-ink",
  ok: "border-ok-line bg-ok-soft text-ink",
  neutral: "border-line bg-subtle text-ink",
};
const bannerIcon: Record<BannerTone, ReactNode> = {
  info: <Info className="size-4 text-brand" />,
  warn: <TriangleAlert className="size-4 text-warn" />,
  bad: <ShieldAlert className="size-4 text-bad" />,
  ok: <CircleCheck className="size-4 text-ok" />,
  neutral: <Info className="size-4 text-ink-3" />,
};

export function Banner({
  tone = "info",
  title,
  children,
  action,
  className,
}: {
  tone?: BannerTone;
  title?: ReactNode;
  children?: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cx(
        "flex items-start gap-2.5 rounded-md border px-3 py-2.5",
        bannerCls[tone],
        className,
      )}
      role="status"
    >
      <span className="mt-0.5 shrink-0">{bannerIcon[tone]}</span>
      <div className="min-w-0 flex-1 text-sm">
        {title && <p className="font-medium">{title}</p>}
        {children && (
          <div className={cx("text-ink-2", !!title && "mt-0.5 text-[13px]")}>{children}</div>
        )}
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </div>
  );
}
