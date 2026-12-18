import { useSyncExternalStore, type SetStateAction } from "react";
import { uuid } from "../lib/uuid";
import { ago, users, publishedClients, type User } from "../data/mock";

// 当前浏览器标签页内的原型状态，不保存凭据、原始日志或安装包内容。
export function localList<T>(key: string, seed: T[]) {
  const storageKey = "tunneldeck.proto." + key;
  let rows = seed;
  try {
    const saved = sessionStorage.getItem(storageKey);
    if (saved) {
      const parsed = JSON.parse(saved);
      if (Array.isArray(parsed)) rows = parsed;
    }
  } catch {}
  const listeners = new Set<() => void>();
  const read = () => rows;
  const subscribe = (fn: () => void) => {
    listeners.add(fn);
    return () => {
      listeners.delete(fn);
    };
  };
  function set(next: SetStateAction<T[]>) {
    const result = typeof next === "function" ? next(rows) : next;
    // 本地状态只允许保存数组；上游返回异常结构时保留当前数据，避免后续 .map/.filter/.some 崩溃。
    if (!Array.isArray(result)) return;
    if (result === rows) return;
    rows = result;
    try {
      sessionStorage.setItem(storageKey, JSON.stringify(rows));
    } catch {}
    listeners.forEach((fn) => fn());
  }
  return { read, set, useRows: () => useSyncExternalStore(subscribe, read, read) };
}
export type Account = User & { note?: string; revokedAt?: string; changeOnRestore?: boolean };
export const directory = localList<Account>("directory", users);
export type Client = {
  id: string;
  platform: string;
  name: string;
  version: string;
  kind: "package" | "link";
  url: string;
  sha: string;
  description: string;
  status: "草稿" | "已发布" | "已撤回";
  creator: string;
  size?: number;
  publishedAt?: string;
};
const clients = localList<Client>(
  "clients",
  publishedClients.map((p, i) => ({
    ...p,
    version: ["2.6.10", "4.0.1", "3.5.0"][i],
    platform: ["Windows", "macOS", "iOS / Android"][i],
    sha: ["d69a4b13", "f7c529b1", "af57ce26"][i].repeat(8),
    status: "已发布",
    creator: "zhang.admin",
    url: i ? "https://example.org/client/" + p.id : "",
    description: "演示版本，仅供内部设备使用。",
  })),
);
export const useClients = clients.useRows;
export function saveClient(c: Client) {
  clients.set((xs) => [c, ...xs.filter((x) => x.id !== c.id)]);
}
export const published = () => clients.read().filter((c) => c.status === "已发布");
export function validLink(value: string) {
  try {
    const u = new URL(value);
    return (
      /^https:\/\//i.test(value) &&
      !/[\s\\?#]/.test(value) &&
      u.protocol === "https:" &&
      !u.username &&
      !u.password &&
      !!u.hostname
    );
  } catch {
    return false;
  }
}
export type Audit = {
  actor: string;
  action: string;
  target: string;
  result: string;
  source: string;
  diff: string;
  at: string;
  request: string;
  operation?: string;
};
const examples = [
  ["密码重置", "chen.xin", "撤销会话，要求下次登录改密"],
  ["角色调整", "zhou.yu", "user → admin"],
  ["账号停用", "zhao.lin", "正常 → 已停用"],
  ["创建设备", "d1", "新增设备记录"],
  ["证书续期", "d1", "已更新有效期"],
  ["固定 IP", "d2", "静态分配已核验"],
  ["路由变更", "客户端路由", "已恢复上版"],
  ["NAT 变更", "专属链", "已复验"],
  ["服务配置", "OpenVPN", "常规日志级别"],
  ["断开 VPN", "会话 c4", "已确认连接消失"],
  ["重启", "OpenVPN", "健康核验通过"],
  ["配置下载", "设备 d1", "仅记录获取元数据"],
  ["备份", "归档 B-0027", "归档校验通过"],
  ["恢复", "归档 B-0026", "版本不兼容，已阻止"],
  ["告警确认", "TD-107", "待确认 → 已确认"],
  ["发布安装包", "Windows · 2.6.10", "草稿 → 已发布"],
];
const journal = localList<Audit>(
  "audit",
  examples.map(([action, target, diff], i) => ({
    actor: i % 2 ? "zhou.yu" : "zhang.admin",
    action,
    target,
    diff,
    at: ago(55 + i * 45),
    source: "管理台",
    result: i === 13 ? "失败" : "成功",
    request: `req-demo-${110 + i}`,
  })),
);
export const useAudit = journal.useRows;
export function record(
  actor: string,
  action: string,
  target: string,
  diff: string,
  result = "成功",
  source = "管理台",
  operation?: string,
  request = "req-" + uuid().slice(0, 12),
) {
  const row = {
    actor,
    action,
    target,
    diff,
    result,
    source,
    operation,
    request,
    at: new Date().toISOString(),
  };
  journal.set((xs) => [row, ...xs]);
  return request;
}
