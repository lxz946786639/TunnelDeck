import type { ApiSession } from "../api/types";
import { fmtDate } from "../lib/format";

export type VpnRow = {
  id: string;
  certificateId: string;
  userId: string;
  startedAt: string;
  endedAt: string | null;
  sourceAddr: string;
  bytesIn: number;
  bytesOut: number;
  cn: string;
  vpn: string;
  epoch: string;
  client: string;
  source: string;
  confidence: string;
  byCN: boolean;
  inferred: boolean;
  reason: string;
};

export function sessionRow(
  session: ApiSession,
  certificate: { id: string; userId?: string } | undefined,
): VpnRow {
  return {
    id: session.id,
    certificateId: session.certificate_id || "",
    userId: certificate?.userId || "",
    startedAt: session.started_at || session.last_sampled_at || "",
    endedAt: session.ended_at ?? null,
    sourceAddr: session.source_ip || "",
    bytesIn: session.bytes_in,
    bytesOut: session.bytes_out,
    cn: session.common_name,
    vpn: session.vpn_ip || "",
    epoch: session.server_epoch,
    client: session.connection_id,
    source: session.source || "",
    confidence: session.confidence || "",
    byCN: false,
    inferred: session.confidence === "inferred",
    reason: session.end_reason || "",
  };
}

export const identity = (c: VpnRow) =>
  [c.id, c.client, c.epoch, c.startedAt, c.cn, c.certificateId, c.userId, c.sourceAddr, c.vpn].join("|");

// 会话结束原因码 → 中文描述。数据库与 API 保留稳定的机器标识符，
// 仅展示层中文化；未收录的原因码原样返回，保证前向兼容。
const sessionEndReasonLabels: Record<string, string> = {
  admin_disconnect: "管理员断开",
  absent_from_status: "连接中断",
  client_disconnect_hook: "客户端断开",
  certificate_expired: "证书到期",
  certificate_lifecycle: "证书吊销/换发",
  certificate_migration: "证书迁移",
};

export function sessionEndReasonLabel(reason: string): string {
  return sessionEndReasonLabels[reason] ?? reason;
}

export function scope(data: VpnRow[], row: VpnRow) {
  return data.filter(
    (c) => !c.endedAt && (row.byCN ? c.cn === row.cn : identity(c) === identity(row)),
  );
}

export const matches = (rows: VpnRow[], targets: VpnRow[]) =>
  targets.length > 0 &&
  scope(rows, targets[0])
    .map(identity)
    .sort()
    .join(",") ===
    targets.map(identity).sort().join(",");

export function endRows(rows: VpnRow[], ids: string[], at: string, reason: string) {
  return rows.map((c) => (!c.endedAt && ids.includes(c.id) ? { ...c, endedAt: at, reason } : c));
}

type Reading = { at: number; epoch: string; up: number; down: number };
export function rate(prev: Reading | null, current: Reading, stale: boolean) {
  if (stale) return { why: "采样过期" };
  if (!prev || current.at <= prev.at || current.at - prev.at > 120000)
    return { why: "缺少连续采样" };
  if (current.epoch !== prev.epoch) return { why: "服务周期变化" };
  if (current.up < prev.up || current.down < prev.down) return { why: "计数器重置" };
  const seconds = (current.at - prev.at) / 1000;
  return {
    up: Math.round((current.up - prev.up) / seconds),
    down: Math.round((current.down - prev.down) / seconds),
  };
}

// 会话行的 bytesIn/bytesOut 是累计值，两次采样之间做差得到实时速率。
export function speed(c: VpnRow, sample: string, stale: boolean) {
  const current = { at: Date.parse(sample), epoch: c.epoch, up: c.bytesIn, down: c.bytesOut };
  return rate(null, current, stale);
}

export const day = 86400000;
export const midnight = (date: string) => Date.parse(date + "T00:00:00+08:00");
export const dateAt = (time: number) => fmtDate(new Date(time).toISOString());
export function bounds(period: string, today: string, from: string, to: string) {
  const local = new Date(today + "T00:00:00Z"),
    t = midnight(today);
  if (period === "日") return [t, t + day];
  if (period === "周") {
    const monday = t - ((local.getUTCDay() + 6) % 7) * day;
    return [monday, monday + 7 * day];
  }
  if (period === "月") {
    const start = t - (local.getUTCDate() - 1) * day;
    local.setUTCMonth(local.getUTCMonth() + 1, 0);
    return [start, start + local.getUTCDate() * day];
  }
  return [midnight(from), midnight(to) + day];
}

// 无明细采样的记录按时间占比切分；累计差值取整以免跨桶重复计数。
export function portion(c: VpnRow, start: number, end: number, cutoff: number) {
  const a = Date.parse(c.startedAt),
    b = c.endedAt ? Date.parse(c.endedAt) : cutoff;
  const left = Math.max(start, a),
    right = Math.min(end, b);
  if (!(right > left)) return null;
  const bytes = (n: number) =>
    Math.round((n * (right - a)) / (b - a)) - Math.round((n * (left - a)) / (b - a));
  return { up: bytes(c.bytesIn), down: bytes(c.bytesOut), duration: right - left };
}
