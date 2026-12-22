import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { useOps, useRefreshOnOpsComplete } from "../state/ops";
import { useSession } from "../state/session";
import {
  OpStatusTag,
  Tag,
  accountStatusMeta,
  certStatusMeta,
  type AccountStatus,
  type CertStatus,
} from "../ds/status";
import { EmptyState } from "../ds/feedback";
import { Select } from "../ds/primitives";
import { listDevices, listSessions, listUsers, watchOperation } from "../api/admin";
import type { ApiDevice, ApiSession, ApiUser } from "../api/types";
import { sessionRow, type VpnRow } from "./vpn";
import { isAbortError, LatestRequest, startVisiblePolling } from "../lib/requests";

import { requestFailureMessage } from "../lib/format";
export type Account = {
  id: string;
  login: string;
  displayName: string;
  role: "admin" | "user";
  accountType: "long" | "temp";
  expiresAt?: string;
  status: AccountStatus;
  createdAt: string;
  note: string;
};

export type Asset = {
  id: string;
  userId: string;
  name: string;
  platform: string;
  certificateId?: string;
  certCN: string;
  certSerial: string;
  certStatus: CertStatus;
  notBefore: string;
  notAfter: string;
  fixedIp: string | null;
  lastSeenAt?: string;
  configReady: boolean;
  unissued: boolean;
  failed: boolean;
  disconnected: boolean;
  memo: string;
  /** Raw device lifecycle state from the API. */
  deviceState: string;
  vpnUsername?: string;
  vpnCredentialState?: string;
  /** Active routing policy projection from the API (list rows). */
  policy?: NonNullable<ApiDevice["policy"]>;
};

export const now = () => new Date().toISOString();
export const serial = () => "TD-" + crypto.randomUUID().slice(0, 8).toUpperCase();
export const count = (list: Asset[], id: string) =>
  list.filter((d) => d.userId === id && d.certStatus !== "revoked").length;
export const valid = (d: Asset) =>
  !d.unissued &&
  !d.failed &&
  ["valid", "expiring"].includes(d.certStatus) &&
  (!d.notAfter || Date.parse(d.notAfter) > Date.now());
export const ready = (d: Asset) => valid(d) && d.configReady !== false;
export const active = (u: Account) => ["active", "first_login"].includes(u.status);
export const expiring = (d: Asset) =>
  valid(d) && !!d.notAfter && Date.parse(d.notAfter) <= Date.now() + 30 * 86400000;

// 证书操作门禁谓词：与后端 certificateAction 的状态校验保持一致。
// 续期/轮换：未签发且证书处于 有效/即将到期/已过期 时可操作。
export const canRenew = (d: Asset) =>
  !d.unissued && ["valid", "expiring", "expired"].includes(d.certStatus);
// 轮换与续期门禁相同：旧证书需处于可续期状态才能轮换。
export const canRotate = (d: Asset) => canRenew(d);
// 吊销：额外允许 revoking（重试卡住的吊销）。
export const canRevoke = (d: Asset) =>
  !d.unissued && ["valid", "expiring", "expired", "revoking"].includes(d.certStatus);
// 删除门禁：仅未签发、已过期、已吊销可删除；处理中状态禁止删除。
export const canDelete = (d: Asset) => {
  if (d.unissued) return true;
  if (["expired", "revoked"].includes(d.certStatus)) return true;
  if (["valid", "expiring"].includes(d.certStatus)) {
    return !!d.notAfter && Date.parse(d.notAfter) <= Date.now();
  }
  return false;
};

function mapUser(user: ApiUser): Account {
  return {
    id: user.id,
    login: user.username,
    displayName: user.display_name,
    role: user.role,
    accountType: user.account_type,
    expiresAt: user.valid_until || undefined,
    status: user.state as AccountStatus,
    createdAt: user.created_at,
    note: user.note,
  };
}

const CERT_STATUS_MAP: Record<string, CertStatus> = {
  pending: "pending",
  valid: "valid",
  expiring: "expiring",
  expired: "expired",
  revoking: "revoking",
  revoked: "revoked",
  failed: "failed",
};

const SERVER_CERT_STATUSES: CertStatus[] = [
  "valid",
  "expiring",
  "expired",
  "revoked",
  "issuing",
  "unissued",
  "failed",
  "disabled",
  "pending",
  "rejected",
];

function mapDevice(device: ApiDevice): Asset {
  const cert = device.certificate;
  // The server derivation (portal_status) is authoritative: it knows about
  // the latest issuance task, so a device whose issuance failed shows
  // "failed" instead of the misleading "unissued". Fall back to the
  // client-side mapping for rows without a derivation.
  const server = device.portal_status;
  const certStatus: CertStatus =
    server && SERVER_CERT_STATUSES.includes(server.cert_status as CertStatus)
      ? (server.cert_status as CertStatus)
      : cert
        ? (CERT_STATUS_MAP[cert.state] ?? "pending")
        : device.state === "rejected"
          ? "rejected"
          : device.state === "failed"
            ? "failed"
            : device.config_ready
              ? "valid"
              : "unissued";
  const cred = device.vpn_credential;
  return {
    id: device.id,
    userId: device.user_id || "",
    name: device.name,
    platform: device.platform,
    certificateId: cert?.id,
    certCN: device.current_cn || "",
    certSerial: cert?.serial || "",
    certStatus,
    notBefore: device.created_at,
    notAfter: cert?.not_after || "",
    fixedIp: null,
    lastSeenAt: device.last_seen_at,
    configReady: cert ? cert.config_ready : device.config_ready,
    unissued: !device.current_cn && !cert,
    failed: device.state === "failed",
    disconnected: device.state !== "active",
    memo: device.note,
    deviceState: device.state,
    vpnUsername: cred?.username,
    policy: device.policy,
    vpnCredentialState: cred
      ? cred.locked
        ? "locked"
        : !cred.enabled
          ? "disabled"
          : cred.password_status === "uninitialized"
            ? "uninitialized"
            : cred.password_status === "changed"
              ? "changed"
              : "initial"
      : undefined,
  };
}

const TERMINAL_STATES = [
  "succeeded",
  "failed",
  "partially_failed",
  "rolled_back",
  "manual_recovery_required",
  "cancelled",
];

function useInventoryState() {
  const { session } = useSession();
  const { ops } = useOps();
  const [users, setUsers] = useState<Account[]>([]);
  const [devices, setDevices] = useState<Asset[]>([]);
  const [sessions, setSessions] = useState<VpnRow[]>([]);
  const [sample, setSample] = useState(() => new Date().toISOString());
  const [stale, setStale] = useState(true);
  const [error, setError] = useState("");
  const requests = useRef(new LatestRequest());

  const refresh = async () => {
    const request = requests.current.start();
    try {
      const [userResult, deviceResult, sessionResult] = await Promise.all([
        listUsers(request.signal),
        listDevices(request.signal),
        listSessions(request.signal),
      ]);
      if (!request.isLatest()) return;
      const userItems = Array.isArray(userResult?.items) ? userResult.items : [];
      const deviceItems = Array.isArray(deviceResult?.items) ? deviceResult.items : [];
      const sessionItems = Array.isArray(sessionResult?.items) ? sessionResult.items : [];
      const mappedUsers = userItems.map(mapUser);
      const mappedDevices = deviceItems.map(mapDevice);
      setUsers(mappedUsers);
      setDevices(mappedDevices);
      setSessions(
        sessionItems.map((item: ApiSession) =>
          sessionRow(
            item,
            mappedDevices.find((d) => d.id === item.device_id),
          ),
        ),
      );
      setSample(new Date().toISOString());
      setStale(false);
      setError("");
    } catch (cause) {
      if (!request.isLatest() || isAbortError(cause)) return;
      setStale(true);
      setError(requestFailureMessage(cause, "数据读取失败"));
    }
  };

  useRefreshOnOpsComplete(() => refresh());

  useEffect(() => {
    void refresh();
    const stopPolling = startVisiblePolling(refresh, 30000);
    return () => {
      requests.current.cancel();
      stopPolling();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const pending = (key: string) =>
    ops.some((op) => !TERMINAL_STATES.includes(op.status) && op.target.includes(key));

  const last = (u: Account) =>
    u.role === "admin" &&
    active(u) &&
    !users.some(
      (x) => x.id !== u.id && x.role === "admin" && x.status === "active" && !x.expiresAt,
    );

  const online = (d: Asset) =>
    sessions.some((c) => !c.endedAt && c.deviceId === d.id) ? "在线" : "离线";

  const value = useMemo(
    () => ({
      users,
      setUsers,
      devices,
      setDevices,
      sessions,
      setSessions,
      online,
      pending,
      last,
      stale,
      error,
      sample,
      refresh,
      me: session?.userId ?? "",
    }),
    [users, devices, sessions, stale, error, sample, ops],
  );

  return value;
}

const Context = createContext<ReturnType<typeof useInventoryState> | null>(null);
export function Inventory({ children }: { children: ReactNode }) {
  return <Context.Provider value={useInventoryState()}>{children}</Context.Provider>;
}
export const useInventory = () => useContext(Context)!;

export function Records({ id }: { id: string }) {
  const { ops } = useOps();
  const related = ops.filter((o) => o.target.includes(id));
  return related.length ? (
    <div className="divide-y divide-line">
      {related.map((o) => (
        <div className="flex w-full items-center justify-between gap-2 py-3 text-left" key={o.id}>
          <span>
            {o.title}
            <small className="block text-ink-3">
              {o.createdAt} · {o.id}
            </small>
          </span>
          <OpStatusTag status={o.status} />
        </div>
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
