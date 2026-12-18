import {
  devices as assets,
  ago,
  inDays,
  deviceRequests,
  type DeviceRequest,
  type Device,
} from "../data/mock";
import { fmtDateTime } from "../lib/format";
import { demoSessions } from "../admin/vpn";
import { localList } from "./system";
import type { Policy } from "./policy";
export type Asset = Device & {
  unissued?: boolean;
  disconnected?: boolean;
  failed?: boolean;
  history?: Device[];
  events?: string[];
  /** 证书级路由/DNS策略版本，新版本在前。 */
  policies?: Policy[];
  issuedPolicy?: number;
  appliedPolicy?: number;
  /** false 表示“证书已签发，客户端配置未就绪”。 */
  configReady?: boolean;
  memo?: string;
};
export const serial = () => crypto.randomUUID().slice(-12).toUpperCase().match(/../g)!.join(":");
export const newAsset = (userId: string, name: string, platform: Device["platform"]): Asset => ({
  userId,
  name,
  platform,
  id: crypto.randomUUID(),
  certCN: "td-dev-" + crypto.randomUUID().slice(0, 8),
  certSerial: "",
  certStatus: "pending",
  notAfter: "",
  notBefore: "",
  fixedIp: null,
  unissued: true,
});
const initial: Asset[] = assets.map((d) =>
  d.id === "d4"
    ? { ...d, certStatus: "expiring" }
    : d.id === "d1"
      ? {
          ...d,
          history: [
            {
              ...d,
              certSerial: "DE:40:83:11:AA:21",
              notBefore: ago(360 * 1440),
              notAfter: ago(30 * 1440),
              certStatus: "expired",
            },
          ],
          events: [`${fmtDateTime(d.notBefore)} · 续期`],
        }
      : d,
);
initial.push(
  {
    ...newAsset("u9", "随行手机", "iOS"),
    id: "d7",
    unissued: false,
    certSerial: serial(),
    certStatus: "expiring",
    notBefore: ago(341 * 1440),
    notAfter: inDays(24),
    lastSeenAt: ago(25),
  },
  newAsset("u9", "测试笔记本", "Linux"),
);
const pol = (
  version: number,
  mode: Policy["mode"],
  routes: string[],
  dns: string[],
  at: string,
  extra: Partial<Policy> = {},
): Policy => ({
  version,
  mode,
  inherited: false,
  routes,
  dns,
  dnsInherited: false,
  dhcp: false,
  source: "管理员设置",
  by: "zhang.admin",
  at,
  reason: "签发",
  result: "已应用",
  appliedAt: at,
  ...extra,
});
const snapshot = (at: string, extra: Partial<Policy> = {}) =>
  pol(1, "split", ["198.51.100.0/25"], ["203.0.113.10"], at, {
    inherited: true,
    dnsInherited: true,
    source: "服务端默认",
    ...extra,
  });
initial.push(
  {
    id: "s1",
    userId: "",
    name: "机房巡检网关",
    platform: "Linux",
    certCN: "td-dev-5c0e19b2",
    certSerial: "5E:1A:9C:03:7B:44:E1:07",
    certStatus: "valid",
    notBefore: ago(60 * 24 * 20),
    notAfter: inDays(345),
    fixedIp: null,
    lastSeenAt: ago(2),
    memo: "用途：机房链路巡检 · 责任人备注：网络运维组（演示）",
  },
  {
    id: "s2",
    userId: "",
    name: "展厅演示终端",
    platform: "Windows",
    certCN: "td-dev-a83d6f40",
    certSerial: "5E:1A:9C:03:7B:44:E1:2C",
    certStatus: "valid",
    notBefore: ago(95),
    notAfter: inDays(365),
    fixedIp: null,
    configReady: false,
    memo: "用途：展厅演示 · 责任人备注：行政接待（演示）",
  },
);
const seeded: Record<string, (d: Asset) => Partial<Asset>> = {
  d1: (d) => ({ policies: [snapshot(d.notBefore)] }),
  d2: (d) =>
    ({
      policies: [pol(1, "full", [], ["203.0.113.10"], d.notBefore, { dnsInherited: true })],
    }),
  d3: (d) => ({ policies: [snapshot(d.notBefore)], appliedPolicy: undefined }),
  d4: (d) => ({ policies: [pol(1, "split", ["198.51.100.64/26"], ["203.0.113.12"], d.notBefore)] }),
  d5: (d) => ({
    policies: [
      pol(2, "split", ["198.51.100.0/26", "198.51.100.64/26"], ["203.0.113.11"], ago(15), {
        reason: "调整策略",
      }),
      snapshot(d.notBefore, { result: "已被替代" }),
    ],
    appliedPolicy: 2,
  }),
  d6: (d) => ({ policies: [snapshot(d.notBefore)] }),
  d7: (d) => ({ policies: [pol(1, "full", [], ["203.0.113.10"], d.notBefore, { dnsInherited: true })] }),
  s1: (d) => ({
    policies: [pol(1, "split", ["198.51.100.0/26"], ["203.0.113.11"], d.notBefore)],
    events: [`${fmtDateTime(d.notBefore)} · 独立设备签发`],
  }),
  s2: (d) => ({
    policies: [
      pol(1, "full", [], ["203.0.113.10"], d.notBefore, {
        dnsInherited: true,
        result: "已签发，配置未就绪",
        appliedAt: undefined,
      }),
    ],
    appliedPolicy: undefined,
    events: [`${fmtDateTime(d.notBefore)} · 独立设备签发（客户端配置写入失败）`],
  }),
};
initial.forEach((d, i) => {
  const extra = seeded[d.id]?.(d);
  if (extra) initial[i] = { issuedPolicy: 1, appliedPolicy: 1, ...extra, ...d, ...pick(extra) };
});
function pick(extra: Partial<Asset>) {
  return "appliedPolicy" in extra ? { appliedPolicy: extra.appliedPolicy } : {};
}
const start = ago(1);

export const fleet = localList("fleet.v2", initial);
export const traffic = localList("traffic.v2", demoSessions(initial));
export const sampled = localList("sample", [start]);
export type Ticket = Omit<DeviceRequest, "status"> & {
  platform: string;
  status: DeviceRequest["status"] | "failed";
  note?: string;
};
export const queue = localList<Ticket>(
  "requests",
  [
    {
      id: "r-demo-4",
      kind: "new_device",
      userId: "u2",
      deviceName: "出差平板",
      platform: "iOS",
      reason: "异地办公",
      status: "failed",
      createdAt: ago(8 * 1440),
      note: "审核时设备名额不足，请核实当前名额后重新申请。",
    },
    ...deviceRequests.map((r, i) => ({ ...r, platform: ["macOS", "iOS", "Windows"][i] })),
  ].sort((a, b) => b.createdAt.localeCompare(a.createdAt)) as Ticket[],
);
export const stages = {
  pending: "待审核",
  approved: "已批准并排队",
  rejected: "已拒绝",
  failed: "失败",
};
export const waiting = (r: Ticket) => r.status === "pending" || r.status === "approved";
