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
import { listCertificateAssets, listSessions, listUsers, watchOperation } from "../api/admin";
import type { ApiCertificateAsset, ApiSession, ApiUser } from "../api/types";
import { sessionRow, type VpnRow } from "./vpn";
import { isAbortError, LatestRequest, startVisiblePolling } from "../lib/requests";

import { requestFailureMessage } from "../lib/format";
export type Account = {
  id: string;
  login: string;
  displayName: string;
  role: "admin" | "user";
  accountType: "long" | "temp";
  source: "registration" | "manual";
  verified: boolean;
  realName: string;
  expiresAt?: string;
  status: AccountStatus;
  createdAt: string;
  note: string;
  deletePending: boolean;
};

export type Asset = {
  id: string;
  userId: string;
  name: string;
  certificateType: "normal" | "temp";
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
  /** Raw certificate lifecycle state from the API. */
  certificateState: string;
  vpnUsername?: string;
  vpnCredentialState?: string;
  /** Active routing policy projection from the API (list rows). */
  policy?: NonNullable<ApiCertificateAsset["policy"]>;
};

export const now = () => new Date().toISOString();
export const serial = () => "TD-" + crypto.randomUUID().slice(0, 8).toUpperCase();
const ownedCertificates = (list: Asset[], id: string) =>
  list.filter((d) => d.userId === id && d.certStatus !== "revoked");

export const normalCertificateCount = (list: Asset[], id: string) =>
  ownedCertificates(list, id).filter((d) => d.certificateType !== "temp").length;

export const tempCertificateCount = (list: Asset[], id: string) =>
  ownedCertificates(list, id).filter((d) => d.certificateType === "temp").length;
export const valid = (d: Asset) =>
  !d.unissued &&
  !d.failed &&
  ["valid", "expiring"].includes(d.certStatus) &&
  (!d.notAfter || Date.parse(d.notAfter) > Date.now());
export const ready = (d: Asset) => valid(d) && d.configReady !== false;
export const active = (u: Account) => ["active", "first_login"].includes(u.status);
export const expiring = (d: Asset) =>
  valid(d) && !!d.notAfter && Date.parse(d.notAfter) <= Date.now() + 30 * 86400000;

// 到期预警谓词：证书已有版本（未签发/失败除外）且 30 天内到期或已过期。
// 首页「即将到期证书」卡片与证书管理「仅看证书到期」过滤共用此口径，
// 保证两处统计与过滤完全一致（含已过期证书）。
export const dueSoon = (d: Asset) =>
  !d.unissued && !d.failed && !!d.notAfter && Date.parse(d.notAfter) <= Date.now() + 30 * 86400000;

// 证书操作门禁谓词：与后端 certificateAction 的状态校验保持一致。
// 续期：仅在证书已过期后可操作（续期是到期后的恢复手段，与门户临时
// 证书续期语义一致）；到期前的延期走重签申请（管理员审批）。
export const canRenew = (d: Asset) => !d.unissued && d.certStatus === "expired";
// 轮换：签发新 CN 并吊销旧证书，有效/即将到期/已过期时均可主动操作。
export const canRotate = (d: Asset) =>
  !d.unissued && ["valid", "expiring", "expired"].includes(d.certStatus);
// 吊销：额外允许 revoking（重试卡住的吊销）。
export const canRevoke = (d: Asset) =>
  !d.unissued && ["valid", "expiring", "expired", "revoking"].includes(d.certStatus);
// 下载：仅证书当前能正常连接使用时提供下载（与后端
// downloadableCertificateAsset 门禁一致）。即将到期仍属有效；过期、吊销、
// 停用证书不可下载：过期走续期，吊销/签发失败走重新签发，停用需先恢复。
// disabled 条件做第二层门禁。
export const canDownload = (d: Asset) => ["valid", "expiring"].includes(d.certStatus);
// Deletion revokes active certificates asynchronously; only pending approval
// and live issuance/revocation tasks must settle first. A failed issuance is
// terminal and must be removable so the user's quota can be recovered.
export const canDelete = (d: Asset) => !["pending", "issuing", "revoking"].includes(d.certStatus);

function mapUser(user: ApiUser): Account {
  return {
    id: user.id,
    login: user.username,
    displayName: user.display_name,
    role: user.role,
    accountType: user.account_type,
    source: user.source || "manual",
    verified: !!user.verified,
    realName: user.real_name || "",
    expiresAt: user.valid_until || undefined,
    status: user.state as AccountStatus,
    createdAt: user.created_at,
    note: user.note,
    deletePending: !!user.delete_pending,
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

function mapCertificateAsset(certificate: ApiCertificateAsset): Asset {
  const cert = certificate.certificate;
  // The server derivation (portal_status) is authoritative: it knows about
  // the latest issuance task, so a certificate whose issuance failed shows
  // "failed" instead of the misleading "unissued". Fall back to the
  // client-side mapping for rows without a derivation.
  const server = certificate.portal_status;
  const certStatus: CertStatus =
    server && SERVER_CERT_STATUSES.includes(server.cert_status as CertStatus)
      ? (server.cert_status as CertStatus)
      : cert
        ? (CERT_STATUS_MAP[cert.state] ?? "pending")
        : certificate.state === "rejected"
          ? "rejected"
          : certificate.state === "failed"
            ? "failed"
            : certificate.config_ready
              ? "valid"
              : "unissued";
  const cred = certificate.vpn_credential;
  return {
    id: certificate.id,
    userId: certificate.user_id || "",
    name: certificate.name,
    certificateType: certificate.certificate_type || "normal",
    platform: certificate.platform,
    certificateId: cert?.id,
    certCN: certificate.current_cn || "",
    certSerial: cert?.serial || "",
    certStatus,
    notBefore: certificate.created_at,
    notAfter: cert?.not_after || "",
    fixedIp: null,
    lastSeenAt: certificate.last_seen_at,
    configReady: cert ? cert.config_ready : certificate.config_ready,
    unissued: !certificate.current_cn && !cert,
    failed: certificate.state === "failed",
    disconnected: certificate.state !== "active",
    memo: certificate.note,
    certificateState: certificate.state,
    vpnUsername: cred?.username,
    policy: certificate.policy,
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
  const [certificates, setCertificateAssets] = useState<Asset[]>([]);
  const [sessions, setSessions] = useState<VpnRow[]>([]);
  const [sample, setSample] = useState(() => new Date().toISOString());
  const [stale, setStale] = useState(true);
  const [error, setError] = useState("");
  const requests = useRef(new LatestRequest());

  const refresh = async () => {
    const request = requests.current.start();
    try {
      const [userResult, certificateResult, sessionResult] = await Promise.all([
        listUsers(request.signal),
        listCertificateAssets(request.signal),
        listSessions(request.signal),
      ]);
      if (!request.isLatest()) return;
      const userItems = Array.isArray(userResult?.items) ? userResult.items : [];
      const certificateItems = Array.isArray(certificateResult?.items)
        ? certificateResult.items
        : [];
      const sessionItems = Array.isArray(sessionResult?.items) ? sessionResult.items : [];
      const mappedUsers = userItems.map(mapUser);
      const mappedCertificateAssets = certificateItems.map(mapCertificateAsset);
      setUsers(mappedUsers);
      setCertificateAssets(mappedCertificateAssets);
      setSessions(
        sessionItems.map((item: ApiSession) =>
          sessionRow(
            item,
            mappedCertificateAssets.find((d) => d.id === item.certificate_id),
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
    sessions.some((c) => !c.endedAt && c.certificateId === d.id) ? "在线" : "离线";

  const value = useMemo(
    () => ({
      users,
      setUsers,
      certificates,
      setCertificateAssets,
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
    [users, certificates, sessions, stale, error, sample, ops],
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
  options: Array<string | { value: string; label: string }>;
}) {
  return (
    <Select aria-label={label} value={value} onChange={(e) => set(e.target.value)}>
      <option value="">{label}</option>
      {options.map((o) => {
        const opt = typeof o === "string" ? { value: o, label: o } : o;
        return (
          <option key={opt.value} value={opt.value}>
            {opt.label}
          </option>
        );
      })}
    </Select>
  );
}
