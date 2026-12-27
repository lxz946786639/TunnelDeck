import type { ReactNode } from "react";
import {
  CircleCheck,
  CircleDashed,
  CircleHelp,
  CircleX,
  Clock,
  Hourglass,
  LoaderCircle,
  RotateCcw,
  ShieldAlert,
  TriangleAlert,
  Circle,
  Ban,
} from "lucide-react";
import { cx } from "./cx";
import { Tooltip } from "./primitives";
import { fmtBytes, fmtDateTime, fmtExactBytes, fmtRelative } from "../lib/format";

export type Tone = "ok" | "warn" | "bad" | "unk" | "brand" | "neutral";

const toneCls: Record<Tone, string> = {
  ok: "bg-ok-soft text-ok border-ok-line",
  warn: "bg-warn-soft text-warn border-warn-line",
  bad: "bg-bad-soft text-bad border-bad-line",
  unk: "bg-unk-soft text-unk border-unk-line border-dashed",
  brand: "bg-brand-soft text-brand border-brand-line",
  neutral: "bg-subtle text-ink-2 border-line",
};

const toneIcon: Record<Tone, ReactNode> = {
  ok: <CircleCheck className="size-3.5" aria-hidden />,
  warn: <TriangleAlert className="size-3.5" aria-hidden />,
  bad: <CircleX className="size-3.5" aria-hidden />,
  unk: <CircleHelp className="size-3.5" aria-hidden />,
  brand: <Circle className="size-2.5 fill-current" aria-hidden />,
  neutral: null,
};

/** 状态标签：颜色 + 图标 + 文字三重表达，色弱用户也能区分。 */
export function Tag({
  tone = "neutral",
  icon,
  children,
  className,
  noIcon,
}: {
  tone?: Tone;
  icon?: ReactNode;
  children: ReactNode;
  className?: string;
  noIcon?: boolean;
}) {
  return (
    <span
      className={cx(
        "inline-flex h-[22px] items-center gap-1 whitespace-nowrap rounded border px-1.5 text-xs font-medium",
        toneCls[tone],
        className,
      )}
    >
      {!noIcon && (icon ?? toneIcon[tone])}
      {children}
    </span>
  );
}

/**
 * 在线/活跃标识：绿色呼吸圆点 + 文字，专用于“会话在线 / 服务在线”这类活跃态，
 * 比带边框的 Tag 更轻、语义更直接。非活跃态（离线 / 未知 / 已结束）仍用 Tag 或纯文本。
 * 呼吸动画自动受全局 prefers-reduced-motion 降级。
 */
export function OnlineBadge({ label = "在线", className }: { label?: string; className?: string }) {
  return (
    <span
      className={cx(
        "inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-medium text-ok",
        className,
      )}
    >
      <span className="relative inline-flex size-2 shrink-0" aria-hidden>
        <span className="absolute inset-0 animate-breathe rounded-full bg-[radial-gradient(circle,var(--color-ok)_0%,transparent_72%)]" />
        <span className="m-auto size-1.5 rounded-full bg-ok" />
      </span>
      {label}
    </span>
  );
}

/** 未经现场确认的部署事实：待核实 / 未配置 / 未知。 */
export function Unverified({
  kind = "待核实",
  note,
}: {
  kind?: "待核实" | "未配置" | "未知";
  note?: string;
}) {
  const icon =
    kind === "未配置" ? (
      <CircleDashed className="size-3.5" />
    ) : kind === "未知" ? (
      <CircleHelp className="size-3.5" />
    ) : (
      <Hourglass className="size-3.5" />
    );
  const tag = (
    <Tag
      tone={kind === "待核实" ? "warn" : "unk"}
      icon={icon}
      className={kind === "待核实" ? "border-dashed" : ""}
    >
      {kind}
    </Tag>
  );
  return note ? <Tooltip content={note}>{tag}</Tooltip> : tag;
}

/* ---------- Operation status ---------- */
export type OpStatus =
  | "queued"
  | "running"
  | "succeeded"
  | "failed"
  | "partially_failed"
  | "rollback_running"
  | "rolled_back"
  | "manual_recovery_required"
  | "cancelled";

export const opStatusMeta: Record<OpStatus, { label: string; tone: Tone; icon: ReactNode }> = {
  queued: { label: "排队中", tone: "neutral", icon: <Clock className="size-3.5" /> },
  running: {
    label: "执行中",
    tone: "brand",
    icon: <LoaderCircle className="size-3.5 animate-spin" />,
  },
  succeeded: { label: "已成功", tone: "ok", icon: <CircleCheck className="size-3.5" /> },
  failed: { label: "失败", tone: "bad", icon: <CircleX className="size-3.5" /> },
  partially_failed: {
    label: "部分失败",
    tone: "warn",
    icon: <TriangleAlert className="size-3.5" />,
  },
  rollback_running: {
    label: "回滚中",
    tone: "warn",
    icon: <RotateCcw className="size-3.5 animate-spin [animation-direction:reverse]" />,
  },
  rolled_back: { label: "已回滚", tone: "warn", icon: <RotateCcw className="size-3.5" /> },
  manual_recovery_required: {
    label: "需人工恢复",
    tone: "bad",
    icon: <ShieldAlert className="size-3.5" />,
  },
  cancelled: { label: "已取消", tone: "unk", icon: <Ban className="size-3.5" /> },
};

export function OpStatusTag({ status, showCode }: { status: OpStatus; showCode?: boolean }) {
  const m = opStatusMeta[status];
  return (
    <Tag tone={m.tone} icon={m.icon}>
      {m.label}
      {showCode && <span className="font-mono text-[10.5px] opacity-70">{status}</span>}
    </Tag>
  );
}

/* ---------- Domain statuses ---------- */
export type AccountStatus =
  | "active"
  | "first_login"
  | "disabled"
  | "expired"
  | "expiring"
  | "disabling";
export const accountStatusMeta: Record<
  AccountStatus,
  { label: string; tone: Tone; icon?: ReactNode }
> = {
  active: { label: "正常", tone: "ok" },
  first_login: { label: "待首次改密", tone: "brand", icon: <Clock className="size-3.5" /> },
  disabled: { label: "已停用", tone: "unk", icon: <Ban className="size-3.5" /> },
  expired: { label: "已到期", tone: "bad", icon: <Hourglass className="size-3.5" /> },
  expiring: { label: "即将到期", tone: "warn", icon: <Hourglass className="size-3.5" /> },
  disabling: {
    label: "停用处理中",
    tone: "warn",
    icon: <LoaderCircle className="size-3.5 animate-spin" />,
  },
};

export type CertStatus =
  | "valid"
  | "expiring"
  | "expired"
  | "revoked"
  | "revoking"
  | "issuing"
  | "unissued"
  | "failed"
  | "disabled"
  | "pending"
  | "rejected";
export const certStatusMeta: Record<CertStatus, { label: string; tone: Tone; icon?: ReactNode }> = {
  valid: { label: "有效", tone: "ok" },
  expiring: { label: "即将到期", tone: "warn" },
  expired: { label: "已过期", tone: "bad", icon: <Hourglass className="size-3.5" /> },
  revoked: { label: "已吊销", tone: "unk", icon: <Ban className="size-3.5" /> },
  revoking: {
    label: "吊销处理中",
    tone: "warn",
    icon: <LoaderCircle className="size-3.5 animate-spin" />,
  },
  issuing: {
    label: "签发中",
    tone: "brand",
    icon: <LoaderCircle className="size-3.5 animate-spin" />,
  },
  unissued: { label: "未签发", tone: "neutral" },
  failed: { label: "签发失败", tone: "bad" },
  disabled: { label: "已停用", tone: "unk", icon: <Ban className="size-3.5" /> },
  pending: { label: "待审批签发", tone: "brand", icon: <Hourglass className="size-3.5" /> },
  rejected: { label: "已拒绝", tone: "unk", icon: <Ban className="size-3.5" /> },
};

export type Severity = "critical" | "warning" | "info";
export const severityMeta: Record<Severity, { label: string; tone: Tone }> = {
  critical: { label: "严重", tone: "bad" },
  warning: { label: "警告", tone: "warn" },
  info: { label: "提示", tone: "brand" },
};

/* ---------- Freshness ---------- */
/** 采集新鲜度：正常 / 已过期（显示最后采集时间）/ 不可用（不展示旧值伪装在线）。 */
export function Freshness({
  at,
  staleAfterSec = 300,
  label = "采集于",
  forceStale,
  unavailable,
  className,
}: {
  at?: string | null;
  staleAfterSec?: number;
  label?: string;
  forceStale?: boolean;
  unavailable?: boolean;
  className?: string;
}) {
  if (unavailable || !at) {
    return (
      <span className={cx("inline-flex items-center gap-1.5 text-xs text-unk", className)}>
        <CircleHelp className="size-3.5" />
        采集不可用{at ? ` · 最后成功 ${fmtDateTime(at, true)}` : " · 无历史记录"}
      </span>
    );
  }
  const age = (Date.now() - new Date(at).getTime()) / 1000;
  const stale = forceStale || age > staleAfterSec;
  return (
    <span
      className={cx(
        "inline-flex items-center gap-1.5 text-xs",
        stale ? "text-warn" : "text-ink-3",
        className,
      )}
    >
      {stale ? (
        <TriangleAlert className="size-3.5" />
      ) : (
        <span className="relative inline-flex size-2">
          <span className="absolute inset-0 rounded-full bg-ok opacity-30" />
          <span className="m-auto size-1.5 rounded-full bg-ok" />
        </span>
      )}
      {stale ? "数据已过期 · 最后采集 " : label + " "}
      <time dateTime={at}>{fmtDateTime(at, true)}</time>
      <span className="opacity-80">（{fmtRelative(at)}）</span>
    </span>
  );
}

/* ---------- Bytes ---------- */
export function Bytes({ value, className }: { value?: number | null; className?: string }) {
  if (value == null) return <span className={cx("text-unk", className)}>未知</span>;
  return (
    <Tooltip content={fmtExactBytes(value)}>
      <span
        tabIndex={0}
        className={cx("cursor-help border-b border-dotted border-ink-3 tabular-nums", className)}
      >
        {fmtBytes(value)}
      </span>
    </Tooltip>
  );
}

export function StatusDot({ tone }: { tone: Tone }) {
  const c = {
    ok: "bg-ok",
    warn: "bg-warn",
    bad: "bg-bad",
    unk: "bg-unk",
    brand: "bg-brand",
    neutral: "bg-ink-3",
  }[tone];
  return <span className={cx("inline-block size-2 shrink-0 rounded-full", c)} aria-hidden />;
}
