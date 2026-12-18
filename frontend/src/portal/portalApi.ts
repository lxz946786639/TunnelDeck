import { directory, published, validLink, record } from "../state/system";
import { uuid } from "../lib/uuid";
// “我的 VPN”门户的数据访问层（原型）。
// 每个函数都以会话中的 userId 为唯一过滤条件，门户代码不直接访问全量数据，
// 也不提供任何获取他人资料、全局任务、日志或审计的方法。
import { fleet, queue, traffic, sampled, waiting, type Ticket } from "../state/fleet";
import type { Session } from "../state/session";
import { myDevices as fetchMyDevices } from "../api/portal";

export function myProfile(s: Session) {
  const u = directory.read().find((x) => x.id === s.userId)!;
  return {
    login: u.login,
    displayName: u.displayName,
    accountType: u.accountType,
    expiresAt: u.expiresAt,
    status: u.status === "first_login" && !s.mustChangePassword ? ("active" as const) : u.status,
  };
}

export function myDevices(s: Session) {
  return fleet
    .read()
    .filter((d) => d.userId === s.userId)
    .map(({ events, history, ...d }) => d);
}

export async function loadMyDevices() {
  return (await fetchMyDevices()).items
}
export function myConnections(s: Session) {
  const ids = new Set(myDevices(s).map((d) => d.id));
  return traffic
    .read()
    .filter((c) => c.userId === s.userId && ids.has(c.deviceId))
    .sort((a, b) => b.startedAt.localeCompare(a.startedAt));
}
export const lastSample = () => sampled.read()[0];
export const myRequests = (s: Session) => queue.read().filter((r) => r.userId === s.userId);
export const clientDownloads = () =>
  published().filter((c) => c.kind === "package" || validLink(c.url));
export const MAX_DEVICES = 3;
export function unavailable(s: Session, id: string) {
  const d = myDevices(s).find((d) => d.id === id);
  if (!d) return "设备不存在或不属于当前账号";
  const u = directory.read().find((x) => x.id === s.userId);
  if (
    !u ||
    u.status !== "active" ||
    (u.expiresAt && Date.parse(u.expiresAt) <= Date.now()) ||
    (u.revokedAt && u.revokedAt >= s.startedAt)
  )
    return "账号或会话已失效";
  if (d.certStatus === "revoked") return "设备已停用，证书已吊销";
  if (d.failed) return "设备状态异常，配置不可用";
  if (d.unissued || d.certStatus === "pending") return "尚未完成证书签发";
  if (d.certStatus === "expired" || Date.parse(d.notAfter) <= Date.now())
    return "证书已过期，请申请重签";
  if (
    !["valid", "expiring"].includes(d.certStatus) ||
    !d.certSerial ||
    !(Date.parse(d.notBefore) <= Date.now() && Date.parse(d.notAfter) > Date.now())
  )
    return "证书状态或有效期未通过核验";
  return "";
}
export function rename(s: Session, id: string, name: string) {
  if (!myDevices(s).some((d) => d.id === id)) return false;
  fleet.set((xs) => xs.map((d) => (d.userId === s.userId && d.id === id ? { ...d, name } : d)));
  record(s.login, "设备改名", id, "仅更新设备名", "成功", "我的 VPN");
  return true;
}
export type Draft = Pick<Ticket, "kind" | "deviceName" | "deviceId" | "platform" | "reason">;
export function submitRequest(s: Session, r: Draft) {
  const devices = myDevices(s).filter((d) => d.certStatus !== "revoked"),
    open = myRequests(s).filter(waiting);
  if (r.kind === "new_device") {
    if (devices.length + open.filter((t) => t.kind === "new_device").length >= MAX_DEVICES)
      return "设备名额已满";
    if (open.some((t) => t.deviceName === r.deviceName)) return "该名称已有申请";
  } else if (
    !devices.some((d) => d.id === r.deviceId) ||
    open.some((t) => t.deviceId === r.deviceId)
  )
    return "设备不可用或已有申请";
  const id = uuid();
  queue.set((xs) => [
    { ...r, id, userId: s.userId, createdAt: new Date().toISOString(), status: "pending" },
    ...xs,
  ]);
  record(
    s.login,
    r.kind === "new_device" ? "新增设备申请" : "重签申请",
    id,
    "等待管理员审核",
    "已受理",
    "我的 VPN",
  );
  return "";
}
