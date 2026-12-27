// 统一的时间与流量格式化。所有时间按 Asia/Shanghai（UTC+08:00）显示。
export const TZ_LABEL = "UTC+08:00 北京时间";

const dtf = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai",
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
});

function parts(d: Date) {
  const p = Object.fromEntries(dtf.formatToParts(d).map((x) => [x.type, x.value]));
  return p as Record<string, string>;
}

export function fmtDateTime(iso?: string | null, withSeconds = false): string {
  if (!iso) return "—";
  const p = parts(new Date(iso));
  return `${p.year}-${p.month}-${p.day} ${p.hour}:${p.minute}${withSeconds ? ":" + p.second : ""}`;
}

export function fmtDate(iso?: string | null): string {
  if (!iso) return "—";
  const p = parts(new Date(iso));
  return `${p.year}-${p.month}-${p.day}`;
}

export function fmtRelative(iso: string, now = Date.now()): string {
  const diff = Math.round((now - new Date(iso).getTime()) / 1000);
  const abs = Math.abs(diff);
  const suffix = diff >= 0 ? "前" : "后";
  if (abs < 60) return diff >= 0 ? "刚刚" : "即将";
  if (abs < 3600) return `${Math.floor(abs / 60)} 分钟${suffix}`;
  if (abs < 86400) return `${Math.floor(abs / 3600)} 小时${suffix}`;
  return `${Math.floor(abs / 86400)} 天${suffix}`;
}

export function daysUntil(iso: string, now = Date.now()): number {
  return Math.floor((new Date(iso).getTime() - now) / 86400000);
}

export type RemainingValidity = {
  expired: boolean;
  /** 距离到期不足一天（包含已过期）。 */
  underOneDay: boolean;
  /** 面向用户的剩余时间文案，例如“剩余 5 小时”或“剩余 2 天”。 */
  text: string;
};

/**
 * 证书剩余有效期文案：不足一天时按小时显示，避免出现“剩余 0 天”。
 * 不足 1 小时按 1 小时显示，以免用户误以为证书已经到期。
 */
export function remainingValidity(iso?: string | null, now = Date.now()): RemainingValidity | null {
  if (!iso) return null;
  const until = new Date(iso).getTime();
  if (Number.isNaN(until)) return null;
  const diff = until - now;
  if (diff <= 0) return { expired: true, underOneDay: true, text: "已过期" };
  if (diff < 86400000) {
    const hours = Math.max(1, Math.floor(diff / 3600000));
    return { expired: false, underOneDay: true, text: `剩余 ${hours} 小时` };
  }
  return { expired: false, underOneDay: false, text: `剩余 ${Math.floor(diff / 86400000)} 天` };
}

export function fmtDuration(sec: number): string {
  if (sec < 60) return `${sec} 秒`;
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (h === 0) return `${m} 分钟`;
  if (h < 24) return `${h} 小时 ${m} 分`;
  return `${Math.floor(h / 24)} 天 ${h % 24} 小时`;
}

const UNITS = ["B", "KiB", "MiB", "GiB", "TiB"];
export function fmtBytes(n?: number | null): string {
  if (n == null) return "未知";
  let v = n;
  let i = 0;
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(v >= 10 ? 1 : 2)} ${UNITS[i]}`;
}

export function fmtExactBytes(n: number): string {
  return `${n.toLocaleString("zh-CN")} 字节`;
}

export function requestFailureMessage(error: unknown, fallback = "请求失败，请稍后重试") {
  if (error && typeof error === "object") {
    const value = error as { message?: unknown; requestId?: unknown };
    const message = typeof value.message === "string" && value.message ? value.message : fallback;
    return typeof value.requestId === "string" && value.requestId
      ? `${message}（请求编号 ${value.requestId}）`
      : message;
  }
  return fallback;
}
