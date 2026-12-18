import { ago, connections, type Connection, type Device } from "../data/mock";
import { fmtDate } from "../lib/format";

export type VpnRow = Connection & {
  cn: string;
  vpn: string;
  epoch: string;
  client: string;
  byCN: boolean;
  inferred: boolean;
  reason: string;
  fault?: "重置" | "周期变化" | "缺失";
};
export function demoSessions(devices: Device[]): VpnRow[] {
  const rows = [...connections];
  function add(
    id: string,
    deviceId: string,
    minutes: number,
    elapsed: number | null,
    sourceAddr: string,
    n: number,
  ) {
    const device = devices.find((d) => d.id === deviceId);
    rows.push({
      id,
      deviceId,
      userId: device?.userId ?? "",
      startedAt: ago(minutes),
      endedAt: elapsed === null ? null : ago(minutes - elapsed),
      sourceAddr,
      bytesIn: Math.floor(n * 9124567),
      bytesOut: Math.floor(n * 2407521),
    });
  }
  add("c7", "d5", 25, null, "192.0.2.82", 31);
  add("c8", "", 19, null, "198.51.100.13", 12);
  add("c9", "d7", 24, null, "203.0.113.49", 67);
  add("c10", "d4", 96, null, "192.0.2.53", 128);
  add("c11", "s1", 33, null, "192.0.2.90", 44);
  for (let i = 0; i < 38; i++) {
    const dur = 15 + ((i * 59) % 260);
    add(
      `h${i}`,
      ["d5", "d1", "d7", "d2"][i % 4],
      dur + 9 + i * 877,
      dur,
      `203.0.113.${40 + (i % 8)}`,
      15 + ((i * 73) % 310),
    );
  }
  return rows.map((c, i) => {
    const d = devices.find((x) => x.id === c.deviceId && x.userId === c.userId);
    const inferred = !!c.endedAt && i % 4 === 2;
    return {
      ...c,
      cn: d?.certCN ?? "td-ext-f19b3e",
      vpn: `198.51.100.${100 + i}`,
      client: `CID-${700 + i}`,
      epoch: "E42",
      byCN: c.deviceId === "d5",
      fault:
        c.id === "c7" ? "重置" : c.id === "c9" ? "周期变化" : c.id === "c8" ? "缺失" : undefined,
      inferred,
      reason: !c.endedAt ? "" : inferred ? "对账发现离线" : i % 3 === 0 ? "连接超时" : "客户端退出",
    };
  });
}
export const identity = (c: VpnRow) =>
  [c.id, c.client, c.epoch, c.startedAt, c.cn, c.deviceId, c.userId, c.sourceAddr, c.vpn].join("|");
export function scope(data: VpnRow[], row: VpnRow) {
  return data.filter(
    (c) => !c.endedAt && (row.byCN ? c.cn === row.cn : identity(c) === identity(row)),
  );
}
export const matches = (rows: VpnRow[], targets: VpnRow[]) =>
  targets.length > 0 &&
  scope(rows, targets[0]).map(identity).sort().join(",") === targets.map(identity).sort().join(",");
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
// 原始模拟数据的 bytesIn 是客户端收到的流量，服务端视角为发送。
export function speed(c: VpnRow, sample: string, stale: boolean) {
  const current = { at: Date.parse(sample), epoch: c.epoch, up: c.bytesIn, down: c.bytesOut };
  const prev =
    c.fault === "缺失"
      ? null
      : {
          at: current.at - 30000,
          epoch: c.fault === "周期变化" ? "E41" : c.epoch,
          up: c.fault === "重置" ? current.up + 1 : current.up - Math.floor(current.up / 50),
          down: current.down - Math.floor(current.down / 70),
        };
  return rate(prev, current, stale);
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
// 无明细采样的演示记录按时间占比切分；累计差值取整以免跨桶重复计数。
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
