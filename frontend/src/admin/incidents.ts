import { record } from "../state/system";
import { useEffect, useState } from "react";
import { ago } from "../data/mock";
import type { Severity } from "../ds/status";
import type { Operation } from "../state/ops";
import { useSession } from "../state/session";
import { listAlerts, ackAlert, resolveAlert } from "../api/admin";
import type { ApiAlert } from "../api/types";
export const states = ["待确认", "已确认", "处理中", "已解决", "重新打开"] as const;
const API_MODE = import.meta.env.VITE_API_MODE === "true" && import.meta.env.VITE_DEMO_MODE !== "true";
type Status = (typeof states)[number];
type Event = { status: Status; at: string; by: string; note: string };
export type Incident = {
  id: string;
  title: string;
  source: string;
  category: string;
  severity: Severity;
  firstAt: string;
  lastAt: string;
  count: number;
  status: Status;
  events: Event[];
  tasks: string[];
};
const examples: [string, string, string, Severity, Status, number, string?][] = [
  ["OpenVPN 不可达", "OpenVPN", "健康探测超时", "critical", "已解决", 3],
  ["代理不可达", "控制代理", "连续未收到状态快照", "warning", "已解决", 4],
  ["PostgreSQL 不可达", "PostgreSQL", "连接检查超时", "critical", "已解决", 2],
  ["登录失败频繁", "本地登录", "短时间内多次登录失败", "warning", "待确认", 6],
  ["证书到期", "家用台式机", "设备证书进入 30 天提醒区间", "warning", "待确认", 2],
  ["证书到期", "外包测试机", "设备证书进入 7 天提醒区间", "warning", "已确认", 3],
  ["CA 到期", "新 PKI", "CA 有效期进入 30 天提醒区间", "warning", "处理中", 1],
  ["IP 余量低", "演示地址池", "可分配地址余量不足", "warning", "已解决", 1],
  ["IP 冲突", "演示地址池", "静态分配发现重复占用", "critical", "重新打开", 3],
  ["异常流量", "工作站", "流量偏离历史基线", "warning", "已确认", 4],
  [
    "配置应用失败",
    "OpenVPN 服务配置",
    "回滚核验失败，需人工恢复",
    "critical",
    "待确认",
    2,
    "op-demo-0029",
  ],
  ["网络应用失败", "受管路由", "健康检查失败，已回滚", "warning", "已解决", 1, "op-demo-0026"],
  [
    "路由策略/CCD 应用失败",
    "展厅演示终端",
    "证书已签发但客户端配置写入失败",
    "critical",
    "待确认",
    1,
    "op-demo-0031",
  ],
  ["CRL 应用失败", "新 PKI", "吊销列表读回不一致", "critical", "已解决", 2, "op-demo-0027"],
  ["备份失败", "一致性归档", "归档校验失败", "critical", "已解决", 1, "op-demo-0025"],
  ["备份过期", "一致性归档", "历史归档超出校验周期", "warning", "已解决", 1],
];
function seed(): Incident[] {
  return examples.map(([category, source, title, severity, status, count, task], i) => {
    const m = status === "已解决" ? 1750 + i * 200 : 8 + i * 5;
    const events: Event[] = [];
    const add = (status: Status, offset: number, note = "") =>
      events.unshift({ status, at: ago(m + offset), by: "zhou.yu", note });
    if (status !== "待确认") add("已确认", 3);
    if (status === "处理中") add(status, 1);
    if (status === "已解决" || status === "重新打开")
      add("已解决", 2, "已完成复验，历史异常已消除。");
    if (status === "重新打开") add(status, 0, "再次检测到相同故障");
    return {
      id: `TD-${101 + i}`,
      category,
      source,
      title,
      severity,
      status,
      count,
      firstAt: ago(m + count * 12),
      lastAt: ago(m + (status === "已解决" ? 5 : 0)),
      events,
      tasks: task ? [task] : [],
    };
  });
}
export function merge(rows: Incident[], item: Incident) {
  const old = rows.find((r) => r.id === item.id);
  if (!old) return [item, ...rows];
  const reopen = old.status === "已解决";
  return rows.map((r) =>
    r.id !== item.id
      ? r
      : {
          ...r,
          lastAt: item.lastAt,
          count: r.count + 1,
          tasks: [...new Set([...item.tasks, ...r.tasks])],
          status: reopen ? ("重新打开" as const) : r.status,
          events: reopen
            ? [
                {
                  status: "重新打开" as const,
                  at: item.lastAt,
                  by: "系统",
                  note: "同一指纹再次触发",
                },
                ...r.events,
              ]
            : r.events,
        },
  );
}
function mapAlert(alert: ApiAlert): Incident {
  const statusMap: Record<string, Status> = {
    open: "待确认", acknowledged: "已确认", in_progress: "处理中", resolved: "已解决", reopened: "重新打开",
  };
  const levelMap: Record<string, Severity> = { critical: "critical", warning: "warning", info: "info" };
  return {
    id: alert.id,
    title: alert.code,
    source: alert.target_type,
    category: alert.code,
    severity: levelMap[alert.level] || "warning",
    firstAt: alert.created_at,
    lastAt: alert.last_seen_at,
    count: alert.count,
    status: statusMap[alert.state] || "待确认",
    events: [],
    tasks: [],
  };
}

export function useIncidents(ops: Operation[]) {
  const { session } = useSession(),
    [localAlerts, set] = useState(seed);
  const [remoteAlerts, setRemoteAlerts] = useState<Incident[] | null>(null);
  useEffect(() => {
    if (!API_MODE) return;
    let alive = true;
    void listAlerts().then((result) => {
      if (alive) setRemoteAlerts(result.items.map(mapAlert));
    }).catch(() => { if (alive) setRemoteAlerts([]); });
    return () => { alive = false; };
  }, []);
  const alerts = remoteAlerts ?? localAlerts;
  const processed = useState(() => new Set<string>())[0];
  const update = (id: string, status: Status, note = "") => {
    record(
      session!.login,
      "告警处理",
      id,
      `${alerts.find((a) => a.id === id)?.status} → ${status}`,
    );
    if (API_MODE) {
      void (status === "已解决" ? resolveAlert(id, note) : ackAlert(id)).catch(() => {});
      setRemoteAlerts((xs) => xs?.map((r) => r.id === id ? { ...r, status } : r) ?? null);
      return;
    }
    set((xs) =>
      xs.map((r) =>
        r.id !== id
          ? r
          : {
              ...r,
              status,
              events: [
                { status, by: session!.login, at: new Date().toISOString(), note },
                ...r.events,
              ],
            },
      ),
    );
  };
  const repeat = (a: Incident) =>
    set((xs) => merge(xs, { ...a, lastAt: new Date().toISOString() }));
  const collect = () => {
    for (const o of ops) {
      if (
        processed.has(o.id) ||
        o.id.startsWith("op-demo") ||
        !["manual_recovery_required", "failed", "rolled_back"].includes(o.status)
      )
        continue;
      processed.add(o.id);
      const category = (
        {
          恢复: "恢复失败",
          备份: "备份失败",
          重启: "OpenVPN 不可达",
          OpenVPN: "配置应用失败",
          "地址池 / IP": "网络应用失败",
          "DNS / 路由": "网络应用失败",
          NAT: "网络应用失败",
        } as Record<string, string>
      )[o.category];
      if (!category) continue;
      const source = o.category === "恢复" ? o.target : o.category,
        code = o.steps.find((s) => s.status === "failed")?.name ?? "核验失败";
      const id = [source, o.status, code].join(" · ");
      set((xs) =>
        merge(xs, {
          id,
          firstAt: o.updatedAt,
          lastAt: o.updatedAt,
          category,
          source,
          title:
            o.title +
            " · " +
            (o.status === "manual_recovery_required" ? "需人工恢复" : code + "失败"),
          tasks: [o.id],
          severity: "critical",
          count: 1,
          status: "待确认",
          events: [],
        }),
      );
    }
  };
  return {
    alerts: [...alerts].sort((a, b) => b.lastAt.localeCompare(a.lastAt)),
    update,
    repeat,
    collect,
  };
}
