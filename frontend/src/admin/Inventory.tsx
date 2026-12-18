import { createContext, useContext, useState, useRef, useEffect, type ReactNode, type SetStateAction } from "react";
import { type User } from "../data/mock";
import { endRows, matches, type VpnRow } from "./vpn";
import type { Connection } from "../data/mock";
import { changeLock, TERMINAL, useOps, type Operation, type SubmitSpec } from "../state/ops";
import { useSession } from "../state/session";
import { useProtoState } from "../state/proto";
import { useToast } from "../ds/overlay";
import { fmtDateTime } from "../lib/format";
import { opStatusMeta, OpStatusTag, Tag, accountStatusMeta, certStatusMeta } from "../ds/status";
import { EmptyState } from "../ds/feedback";
import { Select } from "../ds/primitives";

import { directory, record, type Account } from "../state/system";
import { createOperation, disableUser, listDevices, listUsers, listSessions, listSessionHistory, watchOperation } from "../api/admin";
import type { ApiDevice, ApiSession, ApiUser } from "../api/types";
export type { Account };
import { fleet, traffic, sampled, newAsset, serial, type Asset } from "../state/fleet";
export { newAsset, serial, type Asset };
export const now = () => new Date().toISOString();
export const count = (list: Asset[], id: string) =>
  list.filter((d) => d.userId === id && d.certStatus !== "revoked").length;
export const valid = (d: Asset) =>
  !d.unissued &&
  !d.failed &&
  !!d.certSerial &&
  Date.parse(d.notBefore) <= Date.now() &&
  ["valid", "expiring"].includes(d.certStatus) &&
  Date.parse(d.notAfter) > Date.now();
/** 证书有效且客户端配置已就绪，才允许下载配置。 */
export const ready = (d: Asset) => valid(d) && d.configReady !== false;
export const active = (u: Account) => ["active", "first_login"].includes(u.status);
export const expiring = (d: Asset) =>
  valid(d) && Date.parse(d.notAfter) <= Date.now() + 30 * 86400000;
type Job = { audit?: (op: Operation) => void; keys: string[]; finish?: (op: Operation) => void };
const API_MODE = import.meta.env.VITE_API_MODE === "true" && import.meta.env.VITE_DEMO_MODE !== "true";

function mapUser(user: ApiUser): Account {
  return {
    id: user.id,
    login: user.username,
    displayName: user.display_name,
    role: user.role,
    accountType: user.account_type,
    expiresAt: user.valid_until,
    status: user.state as Account["status"],
    createdAt: user.created_at,
    note: user.note,
  };
}

function mapDevice(device: ApiDevice): Asset {
  return {
    id: device.id,
    userId: device.user_id || "",
    name: device.name,
    platform: device.platform as Asset["platform"],
    certCN: device.current_cn || "",
    certSerial: "",
    certStatus: device.config_ready ? "valid" : "pending",
    notBefore: device.created_at,
    notAfter: "",
    fixedIp: null,
    lastSeenAt: device.last_seen_at,
    configReady: device.config_ready,
    unissued: device.state === "pending",
    failed: device.state === "failed",
    disconnected: device.state !== "active",
    memo: device.note,
  };
}

function mapSession(session: ApiSession, devices: Asset[]): VpnRow {
  const device = devices.find((d) => d.id === session.device_id);
  return {
    id: session.id,
    userId: device?.userId || "",
    deviceId: session.device_id || "",
    startedAt: session.started_at || session.last_sampled_at || "",
    endedAt: session.ended_at,
    sourceAddr: session.source_ip || "",
    bytesIn: session.bytes_in,
    bytesOut: session.bytes_out,
    cn: session.common_name,
    vpn: session.vpn_ip || "",
    epoch: session.server_epoch,
    client: session.connection_id,
    byCN: false,
    inferred: session.source !== "agent",
    reason: session.end_reason || "",
  };
}

function useInventoryState() {
  const localUsers = directory.useRows();
  const localDevices = fleet.useRows();
  const [remoteUsers, setRemoteUsers] = useState<Account[] | null>(null);
  const [remoteDevices, setRemoteDevices] = useState<Asset[] | null>(null);
  useEffect(() => {
    if (!API_MODE) return;
    let alive = true;
    void Promise.all([listUsers(), listDevices()]).then(([userResult, deviceResult]) => {
      if (!alive) return;
      setRemoteUsers(Array.isArray(userResult?.items) ? userResult.items.map(mapUser) : []);
      setRemoteDevices(Array.isArray(deviceResult?.items) ? deviceResult.items.map(mapDevice) : []);
    }).catch(() => {
      if (alive) { setRemoteUsers([]); setRemoteDevices([]); }
    });
    return () => { alive = false; };
  }, []);
  const users = Array.isArray(remoteUsers) ? remoteUsers : localUsers;
  const devices = Array.isArray(remoteDevices) ? remoteDevices : localDevices;
  const setUsers = (next: SetStateAction<Account[]>) => {
    if (API_MODE) setRemoteUsers((current) => typeof next === "function" ? next(current ?? users) : next);
    else directory.set(next);
  };
  const setDevices = (next: SetStateAction<Asset[]>) => {
    if (API_MODE) setRemoteDevices((current) => typeof next === "function" ? next(current ?? devices) : next);
    else fleet.set(next);
  };
  const [localSessions] = traffic.useRows();
  const [remoteSessions, setRemoteSessions] = useState<VpnRow[] | null>(null);
  useEffect(() => {
    if (!API_MODE) return;
    let alive = true;
    void Promise.all([listSessions(), listSessionHistory()]).then(([active, history]) => {
      if (!alive) return;
      const activeItems = Array.isArray(active?.items) ? active.items : [];
      const historyItems = Array.isArray(history?.items) ? history.items : [];
      const mapped = [...activeItems, ...historyItems].map((s) => mapSession(s, devices));
      setRemoteSessions(mapped);
    }).catch(() => { if (alive) setRemoteSessions([]); });
    return () => { alive = false; };
  }, []);
  const sessions = Array.isArray(remoteSessions)
    ? remoteSessions
    : Array.isArray(localSessions)
      ? localSessions
      : [];
  const setSessions = (next: SetStateAction<VpnRow[]>) => {
    if (API_MODE) setRemoteSessions((current) => typeof next === "function" ? next(current ?? sessions) : next);
    else traffic.set(next);
  };
  const [sample] = sampled.useRows();
  const setSample = (at: string) => sampled.set([at]);
  const [, tick] = useState(0);
  const { state } = useProtoState(),
    { session } = useSession(),
    { ops, submit, syncRemote, openOp } = useOps(),
    toast = useToast();
  const jobs = useRef(new Map<string, Job>());
  const seedApplied = useRef(false);
  const [links, setLinks] = useState<Record<string, string[]>>({
    "op-demo-0030": ["u8", "d6"],
    "op-demo-0031": ["s2"],
    "op-demo-0028": ["d1", "d4", "d5", "d6", "u2", "u4", "u9", "u8"],
  });
  const stale = state === "error" || state === "stale" || Date.now() - Date.parse(sample) > 300000;
  const online = (d: Asset) =>
    stale
      ? "未知"
      : !d.disconnected && sessions.some((c) => !c.endedAt && c.deviceId === d.id)
        ? "在线"
        : "离线";
  const records = (key: string) => ops.filter((o) => links[o.id]?.includes(key));
  const pending = (key: string) => records(key).find((o) => !TERMINAL.includes(o.status));
  const run = (keys: string[], spec: SubmitSpec, finish?: Job["finish"], show = true, apiType?: string, apiInput?: Record<string, unknown>) => {
    if (changeLock(ops)) {
      toast({ tone: "warn", title: "当前存在运维变更锁，未提交任务" });
      return "";
    }
    const remote = API_MODE && !!apiType;
    const op = submit(spec, session!.login, remote);
    if (remote && apiType) {
      void createOperation({ type: apiType, target_type: spec.auditTarget ? "device" : "user", input: apiInput }, op.id)
        .then((result) => {
          const stop = watchOperation(result.operation_id, (remoteOp) => {
            syncRemote(op.id, {
              status: remoteOp.state as Operation["status"],
              steps: remoteOp.steps?.length
                ? remoteOp.steps.map((s) => ({
                    name: s.name,
                    status: s.state === "succeeded" ? "done" : s.state === "running" ? "running" : s.state === "failed" ? "failed" : s.state === "skipped" ? "skipped" : "pending",
                    detail: s.detail || undefined,
                  }))
                : op.steps,
            });
            if (TERMINAL.includes(remoteOp.state as Operation["status"])) {
              stop();
              const job = jobs.current.get(op.id);
              if (job) {
                jobs.current.delete(op.id);
                job.finish?.(op);
                job.audit?.({ ...op, status: remoteOp.state as Operation["status"] });
              }
            }
          });
        })
        .catch(() => {
          toast({ tone: "bad", title: "任务提交失败，请重试" });
        });
    }
    // Only controlled labels and internal identifiers enter the audit stream.
    const account = spec.category === "账号";
    const target =
      spec.auditTarget ||
      (account && /^[a-z][a-z0-9._-]{1,31}$/i.test(spec.target)
        ? spec.target
        : keys
            .filter((k) => !k.startsWith("name:"))
            .slice(0, 3)
            .join(" · ") || op.id);
    const action =
      spec.auditAction ||
      (account
        ? spec.title.split(" · ")[0].split("（")[0]
        : spec.category === "证书"
          ? spec.title.split(" · ")[0]
          : spec.category);
    const req = record(
      op.initiator,
      action,
      target,
      "任务已排队，尚未生效",
      "已受理",
      "管理台",
      op.id,
    );
    jobs.current.set(op.id, {
      keys,
      finish,
      audit: (done) =>
        record(
          op.initiator,
          action,
          target,
          done.status === "succeeded"
            ? spec.auditDiff || "步骤执行与核验通过"
            : done.status === "rolled_back"
              ? "变更未生效，已回滚并复验"
              : done.status === "manual_recovery_required"
                ? "核验失败，需人工恢复"
                : done.status === "partially_failed"
                  ? `部分失败：${done.items?.filter((i) => i.status === "failed").length} 项失败，请逐项核对`
                  : "任务失败，请核对分步结果",
          opStatusMeta[done.status].label,
          "后台任务",
          op.id,
          req,
        ),
    });
    setLinks((x) => ({ ...x, [op.id]: keys }));
    if (show) openOp(op.id);
    toast({
      tone: "info",
      title: "任务已受理，尚未生效",
      desc: op.id,
      action: { label: "查看进度", onClick: () => openOp(op.id) },
    });
    return op.id;
  };
  useEffect(() => {
    const timer = setInterval(() => tick((n) => n + 1), 1000);
    return () => clearInterval(timer);
  }, []);
  useEffect(() => {
    for (const op of ops) {
      if (!TERMINAL.includes(op.status)) continue;
      const job = jobs.current.get(op.id);
      if (!job) continue;
      jobs.current.delete(op.id);
      job.finish?.(op);
      job.audit?.(op);
    }
    if (
      !seedApplied.current &&
      ops.some((o) => o.id === "op-demo-0030" && o.status === "succeeded")
    ) {
      seedApplied.current = true;
      setUsers((xs) =>
        xs.some((x) => x.id === "u8" && x.status === "disabling")
          ? xs.map((x) => (x.id === "u8" ? { ...x, status: "disabled" } : x))
          : xs,
      );
      setDevices((xs) =>
        xs.some((d) => d.id === "d6" && d.certStatus === "revoking")
          ? xs.map((d) =>
              d.id === "d6"
                ? {
                    ...d,
                    certStatus: "revoked",
                    disconnected: true,
                    events: [`${fmtDateTime(now())} · 吊销`],
                  }
                : d,
            )
          : xs,
      );
    }
  }, [ops]);
  const snapshot = useRef({ sessions, sample, state, devices });
  snapshot.current = { sessions, sample, state, devices };
  function check(targets: VpnRow[], removed = false) {
    const s = snapshot.current;
    if (s.state !== "normal" || Date.now() - Date.parse(s.sample) > 300000)
      return "代理不可用或快照过期，无法核验会话。";
    if (removed) {
      if (
        s.sessions.some(
          (c) =>
            !c.endedAt &&
            targets.some((t) => t.id === c.id || (t.client === c.client && t.epoch === c.epoch)),
        )
      )
        return "最新快照仍包含目标连接，断开未核实。";
    } else if (
      !matches(s.sessions, targets) ||
      targets.some(
        (c) =>
          !c.deviceId ||
          !s.devices.some(
            (d) =>
              d.id === c.deviceId && d.userId === c.userId && d.certCN === c.cn && !d.disconnected,
          ),
      )
    )
      return "会话标识、设备或影响范围已变化，请重新采集。";
  }
  const commands = useRef(new Map<string, VpnRow[]>());
  function disconnect(targets: VpnRow[], label: string) {
    const problem = check(targets);
    if (problem || targets.some((c) => pending(c.deviceId)))
      return toast({ tone: "warn", title: problem || "关联设备正在处理其他任务。" });
    const id = run([...new Set(targets.flatMap((c) => [c.userId, c.deviceId, c.id]))], {
      category: "VPN 连接",
      auditAction: "断开 VPN",
      auditTarget: targets.map((t) => t.id).join(" · "),
      title: `断开 VPN · ${label}`,
      target:
        label +
        " · " +
        targets[0].cn +
        " · " +
        targets.map((c) => c.id + " / " + c.client).join("、"),
      steps: ["复核会话、服务周期和连接标识", "提交断开请求", "重新采集并核验目标连接已消失"],
      checkStep: (i) => check(targets, i === 2),
    });
    if (id) commands.current.set(id, targets);
  }
  useEffect(() => {
    for (const op of ops) {
      const targets = commands.current.get(op.id);
      if (!targets) continue;
      if (TERMINAL.includes(op.status)) {
        commands.current.delete(op.id);
        continue;
      }
      if (op.steps[2].status !== "running" || check(targets)) continue;
      const at = now();
      setSessions((xs) =>
        endRows(
          xs,
          targets.map((t) => t.id),
          at,
          "管理员断开",
        ),
      );
      setSample(at);
      commands.current.delete(op.id);
    }
  }, [ops]);
  useEffect(() => {
    const ended = sessions.filter(
      (c) => !c.endedAt && devices.some((d) => d.id === c.deviceId && d.disconnected),
    );
    if (ended.length)
      setSessions((xs) =>
        endRows(
          xs,
          ended.map((c) => c.id),
          now(),
          "账号或证书变更",
        ),
      );
  }, [devices, sessions]);
  const stop = (u: Account, expiry: boolean, partial = false) => {
    if (changeLock(ops))
      return toast({ tone: "warn", title: "当前存在运维变更锁，未提交停用任务。" });
    const targets = devices.filter((d) => d.userId === u.id && d.certStatus !== "revoked");
    setUsers((xs) =>
      xs.map((x) =>
        x.id === u.id
          ? {
              ...u,
              status: "disabling",
              changeOnRestore: x.status === "first_login",
              revokedAt: now(),
            }
          : x,
      ),
    );
    run(
      [u.id, ...targets.map((d) => d.id)],
      {
        title: `${expiry ? "账号到期" : "停用账号"} · ${u.login}`,
        category: "账号",
        auditDiff: expiry ? "已到期，撤销会话并限制下载" : "已停用，撤销会话并限制下载",
        target: u.login,
        steps: [
          "限制登录与配置下载",
          "撤销 Web 会话",
          `逐台处理该用户名下 ${targets.length} 台用户设备：断开 VPN 并吊销证书`,
          "发布并核验 CRL，清理已无有效证书的客户端配置",
          "核对用户设备与会话结果（独立设备不在本次范围）",
        ],
        items: targets.length
          ? targets.map((d) => `${d.name} · ${d.certCN} · 用户设备（归属 ${u.login}）`)
          : undefined,
        itemsStep: 2,
        itemFail: partial ? [1] : [],
      },
      (op) => {
        setUsers((xs) =>
          xs.map((x) => (x.id === u.id ? { ...x, status: expiry ? "expired" : "disabled" } : x)),
        );
        if (API_MODE) void disableUser(u.id).catch(() => {});
        setDevices((xs) =>
          xs.map((d) => {
            const i = targets.findIndex((t) => t.id === d.id);
            if (i < 0) return d;
            return op.items?.[i]?.status === "succeeded"
              ? {
                  ...d,
                  certStatus: "revoked",
                  disconnected: true,
                  failed: false,
                  appliedPolicy: undefined,
                  events: [`${fmtDateTime(op.updatedAt)} · 吊销`, ...(d.events ?? [])],
                }
              : { ...d, failed: true };
          }),
        );
      },
    );
  };
  const last = (u: Account) =>
    u.role === "admin" &&
    active(u) &&
    !users.some(
      (x) =>
        x.id !== u.id &&
        x.role === "admin" &&
        x.status === "active" &&
        !x.expiresAt &&
        (!pending(x.id) || x.id === session!.userId),
    );
  useEffect(() => {
    for (const u of users)
      if (
        active(u) &&
        u.expiresAt &&
        Date.parse(u.expiresAt) <= Date.now() &&
        !pending(u.id) &&
        !last(u) &&
        ![...jobs.current.values()].some((j) => j.keys.includes(u.id))
      )
        stop(u, true);
  });
  return {
    users,
    setUsers,
    devices,
    setDevices,
    online,
    sessions,
    check,
    disconnect,
    records,
    pending,
    run,
    last,
    stop,
    sample,
    stale,
    refresh: () => setSample(now()),
    me: session!.userId,
  };
}
const Context = createContext<ReturnType<typeof useInventoryState> | null>(null);
export function Inventory({ children }: { children: ReactNode }) {
  return <Context.Provider value={useInventoryState()}>{children}</Context.Provider>;
}
export const useInventory = () => useContext(Context)!;
export function Records({ id }: { id: string }) {
  const { records } = useInventory(),
    { openOp } = useOps();
  return records(id).length ? (
    <div className="divide-y divide-line">
      {records(id).map((o) => (
        <button
          className="flex w-full items-center justify-between gap-2 py-3 text-left hover:text-brand"
          key={o.id}
          onClick={() => openOp(o.id)}
        >
          <span>
            {o.title}
            <small className="block text-ink-3">
              {o.initiator} · {fmtDateTime(o.createdAt)} · {o.id}
            </small>
          </span>
          <OpStatusTag status={o.status} />
        </button>
      ))}
    </div>
  ) : (
    <EmptyState compact title="暂无操作记录" />
  );
}
export function Status({ user }: { user: Account }) {
  const m = accountStatusMeta[user.status];
  return (
    <Tag tone={m.tone} icon={m.icon}>
      {m.label}
    </Tag>
  );
}
export function Cert({ d }: { d: Asset }) {
  const m = certStatusMeta[d.certStatus];
  return d.failed ? (
    <Tag tone="bad">核验失败</Tag>
  ) : d.unissued ? (
    <Tag>未签发</Tag>
  ) : (
    <Tag tone={m.tone} icon={m.icon}>
      {m.label}
    </Tag>
  );
}
export function Filter({
  label,
  value,
  set,
  options,
}: {
  label: string;
  value: string;
  set: (v: string) => void;
  options: string[];
}) {
  return (
    <Select aria-label={label} value={value} onChange={(e) => set(e.target.value)}>
      <option value="">{label}</option>
      {options.map((v) => (
        <option key={v}>{v}</option>
      ))}
    </Select>
  );
}
