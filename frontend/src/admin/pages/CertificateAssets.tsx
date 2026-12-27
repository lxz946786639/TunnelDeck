import { useEffect, useMemo, useRef, useState } from "react";
import {
  Ban,
  Download,
  Hourglass,
  Plus,
  RefreshCcw,
  Settings2,
  ShieldX,
  RotateCw,
  KeyRound,
  Copy,
  Check,
  Trash2,
} from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
  Checkbox,
  DescList,
  Field,
  Mono,
  PageHeader,
  Input,
  PasswordInput,
  SearchInput,
  Select,
  Tabs,
  Textarea,
  Tooltip,
} from "../../ds/primitives";
import { Banner, EmptyState } from "../../ds/feedback";
import { Tag, certStatusMeta, type CertStatus } from "../../ds/status";
import {
  Cert,
  expiring,
  dueSoon,
  canRenew,
  canRotate,
  canRevoke,
  canDelete,
  canDownload,
  Filter,
  useInventory,
  type Account,
  type Asset,
} from "../Inventory";
import { ConfirmDialog, Drawer, Modal, useToast } from "../../ds/overlay";
import { DataTable, FilterBar } from "../../ds/table";
import { fmtDate, fmtDateTime, remainingValidity, requestFailureMessage } from "../../lib/format";
import { useOps, useRefreshOnOpsComplete } from "../../state/ops";
import { useRouter } from "../../lib/router";
import IssueWizard, { type IssuePreset } from "../IssueWizard";
import { PolicyAdjust, PolicyHistory } from "../PolicyForm";
import {
  certificateAction,
  deleteCertificateAsset,
  disableCertificateAsset,
  getTempCertificateSettings,
  saveTempCertificateSettings,
  downloadCertificateAssetProfile,
  getCertificateAssetIPAllocation,
  getCertificateAssetRoutingPolicy,
  getCertificateVpnCredential,
  getPoolAvailable,
  listCertificateRequests,
  listCertificateAssets,
  revealInitialCertificateAssetVpnPassword,
  restoreCertificateAsset,
  reviewCertificateRequest,
  setCertificateAssetVpnPassword,
  unlockCertificateVpnCredential,
} from "../../api/admin";
import FixedIpSelect from "../../components/FixedIpSelect";
import type { ApiCertificateRequest, ApiPolicyRevision, ApiVpnCredential } from "../../api/types";
import { CertificateTimelineCard } from "../../components/CertificateTimeline";
import { getCertificateAssetTimeline } from "../../api/admin";
import { useConfig } from "../ConfigStore";
import { invalidateSystemSettings, useSystemSettings } from "../../state/systemSettings";
import { PolicyEditor, PolicyFacts, Prechecks } from "../PolicyForm";
import {
  compareRequestedRoutes,
  defaultsFrom,
  draftFrom,
  precheck,
  resolve,
  routeErrors,
  normalize as normalizeRoutes,
  type PolicyDraft,
  type Resolved,
} from "../../state/policy";

const platforms = ["Windows", "macOS", "Linux", "iOS", "Android"];
const certificateKind = (p: string) => (["iOS", "Android"].includes(p) ? "移动证书" : "计算机");
const ownership = (d: Asset) => (d.userId ? "用户证书" : "独立证书");
const isTempAsset = (d: Asset) => d.certificateType === "temp";
/** 后台「证书管理」右上角的临时证书配置弹窗。 */
function TempCertificateSettingsDialog({
  open,
  onClose,
  onSaved,
}: {
  open: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const toast = useToast();
  const { defaults, defaultsLoading, defaultsError, refreshDefaults } = useConfig();
  const allowedRoutes = useMemo(
    () => Array.from(new Set(defaults?.allowed_routes ?? [])),
    [defaults],
  );
  const [enabled, setEnabled] = useState(true);
  const [routes, setRoutes] = useState<string[]>([]);
  const [hours, setHours] = useState(24);
  const [limit, setLimit] = useState(1);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const routeErrorsList = routeErrors(routes, allowedRoutes);
  const availableRoutes = allowedRoutes.filter((cidr) => !routes.includes(cidr));

  useEffect(() => {
    if (!open) return;
    setErr("");
    setRoutes([]);
    setLoading(true);
    getTempCertificateSettings()
      .then((res) => {
        setEnabled(res.settings.temp_cert_enabled);
        setRoutes(res.settings.temp_cert_allowed_routes || []);
        setHours(res.settings.temp_cert_validity_hours);
        setLimit(res.settings.temp_cert_limit_per_user);
      })
      .catch((cause) => setErr(requestFailureMessage(cause, "临时证书配置读取失败")))
      .finally(() => setLoading(false));
  }, [open]);

  const updateRoute = (index: number, value: string) => {
    setRoutes((current) => current.map((item, i) => (i === index ? value : item)));
  };

  const save = async () => {
    if (enabled && !routes.length) return setErr("启用临时证书时必须配置至少一个开放网段");
    if (enabled) {
      const firstError = routeErrorsList.find(Boolean);
      if (firstError) return setErr(firstError);
    }
    if (!Number.isInteger(hours) || hours < 1 || hours > 720)
      return setErr("有效期须为 1–720 小时");
    if (!Number.isInteger(limit) || limit < 1 || limit > 20)
      return setErr("每用户数量上限须为 1–20");
    setBusy(true);
    setErr("");
    try {
      await saveTempCertificateSettings({
        temp_cert_enabled: enabled,
        temp_cert_allowed_routes: normalizeRoutes(routes).sort(),
        temp_cert_validity_hours: hours,
        temp_cert_limit_per_user: limit,
      });
      invalidateSystemSettings();
      onSaved();
      onClose();
      toast({ tone: "ok", title: "临时证书配置已保存", desc: "配置立即生效，无需重启服务。" });
    } catch (cause) {
      setErr(requestFailureMessage(cause, "保存失败"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="临时证书配置"
      desc="配置临时证书的开放网段、有效期与每用户同时拥有数量；开放网段可从批准范围选择或手动输入。"
      width={560}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" loading={busy} disabled={loading} onClick={() => void save()}>
            保存
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {err && <Banner tone="warn">{err}</Banner>}
        <label className="flex items-center gap-2 text-sm text-ink">
          <Checkbox checked={enabled} onChange={setEnabled} />
          开放临时证书免审批申请
        </label>
        {defaultsError && (
          <Banner
            tone="warn"
            action={
              <Button size="sm" variant="ghost" onClick={() => void refreshDefaults()}>
                重试
              </Button>
            }
          >
            批准路由范围读取失败：{defaultsError}
          </Banner>
        )}
        <Field
          label="开放网段（IPv4 CIDR，每行一个）"
          required={enabled}
          error={enabled ? (routeErrorsList.find(Boolean) ?? null) : null}
          hint={
            defaultsLoading
              ? "批准路由范围读取中…"
              : allowedRoutes.length
                ? `可从批准范围选择，也可手动输入；当前批准 ${allowedRoutes.length} 个网段，输入不得超出批准范围`
                : "服务端尚未配置批准路由，可手动输入合法 CIDR；建议先在网络管理中设置批准路由范围"
          }
        >
          <div className="space-y-2">
            {routes.map((route, index) => (
              <div key={index} className="flex items-center gap-2">
                <Input
                  value={route}
                  placeholder="172.16.30.0/24"
                  invalid={enabled && !!routeErrorsList[index]}
                  onChange={(e) => updateRoute(index, e.target.value)}
                />
                <Button
                  variant="ghost"
                  size="sm"
                  icon={<Trash2 size={14} />}
                  aria-label="删除该行"
                  onClick={() => setRoutes((current) => current.filter((_, i) => i !== index))}
                />
              </div>
            ))}
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                icon={<Plus size={14} />}
                onClick={() => setRoutes((current) => [...current, ""])}
              >
                添加网段
              </Button>
              {availableRoutes.length > 0 && (
                <Select
                  aria-label="从批准范围选择"
                  value=""
                  onChange={(e) => {
                    if (e.target.value) setRoutes((current) => [...current, e.target.value]);
                  }}
                >
                  <option value="">从批准范围选择…</option>
                  {availableRoutes.map((cidr) => (
                    <option key={cidr} value={cidr}>
                      {cidr}
                    </option>
                  ))}
                </Select>
              )}
            </div>
          </div>
        </Field>
        <div className="grid grid-cols-2 gap-3">
          <Field label="有效期（小时）" required hint="1–720 小时">
            <Input
              type="number"
              min={1}
              max={720}
              value={hours}
              onChange={(e) => setHours(Number(e.target.value))}
            />
          </Field>
          <Field label="每用户数量上限" required hint="1–20 张，默认 1">
            <Input
              type="number"
              min={1}
              max={20}
              value={limit}
              onChange={(e) => setLimit(Number(e.target.value))}
            />
          </Field>
        </div>
      </div>
    </Modal>
  );
}

const policyModeLabel = (mode?: string) =>
  mode === "full_tunnel" ? "全流量" : mode === "split_tunnel" ? "指定网段" : "";
const policySortKey = (policy?: { mode: string }) => {
  if (!policy) return "zz";
  return policy.mode === "full_tunnel" ? "a" : "b";
};

/** 列表行的路由策略概况：模式 + 网段数；悬停显示完整网段与 DNS。完整配置见「路由策略」抽屉。 */
function PolicyCell({
  policy,
}: {
  policy?: { mode: string; route_cidrs: string[]; dns_servers: string[]; inherited: boolean };
}) {
  if (!policy) return <>—</>;
  const modeLabel = policyModeLabel(policy.mode);
  const routeCount = policy.route_cidrs.length;
  const summary =
    policy.mode === "full_tunnel"
      ? modeLabel
      : routeCount > 0
        ? modeLabel + "·" + routeCount + "个网段"
        : modeLabel + "·无网段";
  const routes = policy.route_cidrs.join("、") || "仅 VPN 内网可达";
  const dns = policy.dns_servers.join("、") || "不推送";
  return (
    <Tooltip content={policyModeLabel(policy.mode) + " · 路由 " + routes + " · DNS " + dns}>
      <span className="inline-flex items-center gap-1 whitespace-nowrap">
        <span>{summary}</span>
        {policy.inherited && <Tag tone="neutral">继承默认</Tag>}
      </span>
    </Tooltip>
  );
}
const ownerName = (d: Asset, users: Account[]) =>
  d.userId ? (users.find((u) => u.id === d.userId)?.login ?? "未知用户") : "独立证书";
/** 证书关联的待审批/已拒绝申请状态（无关联申请时为 undefined）。 */
const reviewStateOf = (
  d: Asset,
  requests: ApiCertificateRequest[],
): "pending" | "rejected" | undefined => {
  for (const r of requests) {
    if (r.certificate_id !== d.id || (r.state !== "pending" && r.state !== "rejected")) continue;
    return r.state as "pending" | "rejected";
  }
  return undefined;
};

/** 证书申请状态中文标签（含服务端派生的 display_state）。 */
const requestStateLabel = (state: string) =>
  state === "pending"
    ? "待审核"
    : state === "issuing"
      ? "签发中"
      : state === "approved"
        ? "已通过"
        : state === "completed"
          ? "已完成"
          : state === "issue_failed"
            ? "签发失败"
            : state === "rejected"
              ? "已拒绝"
              : state;

/** 证书申请状态文字颜色。 */
const requestStateClass = (state: string) =>
  state === "pending"
    ? "text-warn"
    : state === "issuing"
      ? "text-brand"
      : state === "approved" || state === "completed"
        ? "text-ok"
        : state === "issue_failed"
          ? "text-bad"
          : "text-ink-3";

/** 待审批/已拒绝申请的证书状态标签；无关联申请时返回 undefined。 */
const reviewTag = (state?: "pending" | "rejected") =>
  state === "pending" ? (
    <Tag tone="brand" icon={<Hourglass size={13} />}>
      待审批签发
    </Tag>
  ) : state === "rejected" ? (
    <Tag tone="unk" icon={<Ban size={13} />}>
      已拒绝签发
    </Tag>
  ) : undefined;

export default function CertificateAssets() {
  const { users, certificates, refresh } = useInventory();
  const { defaults, serverRoutes } = useConfig();
  const settings = useSystemSettings();
  const { path: routePath, navigate } = useRouter();
  const { openOp, upsertOperation, setCenterOpen } = useOps();
  const [tab, setTab] = useState<"certificates" | "requests">("certificates");
  const [q, setQ] = useState("");
  const [platform, setPlatform] = useState("");
  const [certOnly, setCertOnly] = useState(false);
  const [status, setStatus] = useState("");
  const [owner, setOwner] = useState("");
  const [ctype, setCtype] = useState("");
  const [expireFrom, setExpireFrom] = useState("");
  const [expireTo, setExpireTo] = useState("");
  const [rq, setRq] = useState("");
  const [rstate, setRstate] = useState("");
  const [ruser, setRuser] = useState("");
  const [rplatform, setRplatform] = useState("");
  const [detail, show] = useState<Asset>();
  const [policyOpen, setPolicyOpen] = useState<Asset>();
  const [tempSettingsOpen, setTempSettingsOpen] = useState(false);
  const [policyData, setPolicyData] = useState<{
    active?: ApiPolicyRevision;
    revisions: ApiPolicyRevision[];
  } | null>(null);
  const [ip, setIp] = useState<{ allocated: boolean; address?: string } | null>(null);
  const [issue, setIssue] = useState<IssuePreset | null>(null);
  const [busy, setBusy] = useState(false);
  const [credential, setCredential] = useState<ApiVpnCredential | null>(null);
  const [oneTimePassword, setOneTimePassword] = useState<{
    username: string;
    password: string;
    title: string;
    repeatable?: boolean;
  } | null>(null);
  const [credBusy, setCredBusy] = useState(false);
  const [passwordModal, setPasswordModal] = useState(false);
  const [manualMode, setManualMode] = useState(false);
  const [manualPassword, setManualPassword] = useState("");
  const [reviewTarget, setReviewTarget] = useState<{
    request: ApiCertificateRequest;
    action: "approve" | "reject";
  }>();
  const [reviewActiveRevision, setReviewActiveRevision] = useState<ApiPolicyRevision | null>(null);
  const [reviewConfig, setReviewConfig] = useState<{
    certificate_name: string;
    platform: string;
    validity_days: number;
    fixed_ip: string;
    draft: PolicyDraft;
    coverageExceptionNote: string;
    reviewNote: string;
  }>();
  const [error, setError] = useState("");
  const [confirmRevoke, setConfirmRevoke] = useState<Asset>();
  const [confirmCertAction, setConfirmCertAction] = useState<{
    asset: Asset;
    action: "renew" | "rotate";
  }>();
  const [renewValidityDays, setRenewValidityDays] = useState(365);
  const [rotateValidityDays, setRotateValidityDays] = useState(365);
  const [rotateCredentialMode, setRotateCredentialMode] = useState<"keep" | "auto" | "manual">(
    "keep",
  );
  const [rotatePassword, setRotatePassword] = useState("");
  const [certActionPolicy, setCertActionPolicy] = useState<ApiPolicyRevision | null>(null);
  const [confirmDisable, setConfirmDisable] = useState<Asset>();
  const [confirmDelete, setConfirmDelete] = useState<Asset>();

  const [copied, setCopied] = useState<string>();
  const [notice, setNotice] = useState("");
  const [requests, setRequests] = useState<ApiCertificateRequest[]>([]);
  const [requestsLoading, setRequestsLoading] = useState(false);
  const [requestsLoaded, setRequestsLoaded] = useState(false);
  const [linkedMissing, setLinkedMissing] = useState(false);
  const linkedRequestHandled = useRef("");

  const loadRequests = async () => {
    setRequestsLoading(true);
    try {
      const result = await listCertificateRequests();
      setRequests(result.items);
    } catch (cause) {
      setRequests([]);
      setError(requestFailureMessage(cause, "证书申请列表读取失败"));
    } finally {
      setRequestsLoading(false);
      setRequestsLoaded(true);
    }
  };
  useRefreshOnOpsComplete(() => loadRequests());
  // 证书列表与签发申请列表共用申请数据：证书列表依据关联申请判定
  // 「待审批签发 / 已拒绝签发」，因此进入页面即加载，切换 tab 也刷新。
  useEffect(() => {
    void loadRequests();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab]);
  // ?cert=1 deep link from the alert center: focus the certificate list on
  // certificates that are about to expire.
  const queryParams = new URLSearchParams(routePath.split("?")[1] ?? "");
  const certParam = queryParams.get("cert") || "";
  const dueParam = queryParams.get("due") || "";
  const requestParam = queryParams.get("request") || "";
  useEffect(() => {
    if (!certParam && !dueParam) return;
    setTab("certificates");
    setCertOnly(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [certParam, dueParam]);
  useEffect(() => {
    if (!requestParam) return;
    setTab("requests");
    setCertOnly(false);
    linkedRequestHandled.current = "";
    setLinkedMissing(false);
    setRequestsLoaded(false);
    void loadRequests();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [requestParam]);

  const openPolicy = async (d: Asset) => {
    if (isTempAsset(d)) return;
    setPolicyData(null);
    setPolicyOpen(d);
    try {
      const policy = await getCertificateAssetRoutingPolicy(d.id);
      setPolicyData({ active: policy?.active_policy, revisions: policy?.revisions ?? [] });
    } catch (cause) {
      setPolicyData({ revisions: [] });
      setError(requestFailureMessage(cause, "证书策略读取失败"));
    }
  };

  const openDetail = async (d: Asset) => {
    show(d);
    setError("");
    setPolicyData(null);
    setIp(null);
    // 先清空上一台证书的凭据状态，避免详情加载期间残留显示。
    setCredential(null);
    setOneTimePassword(null);
    setPasswordModal(false);
    setManualMode(false);
    setManualPassword("");
    try {
      const partialFailure = (cause: unknown) => {
        setError(requestFailureMessage(cause, "部分证书详情读取失败"));
        return null;
      };
      const [policy, allocation, cred] = await Promise.all([
        getCertificateAssetRoutingPolicy(d.id).catch(partialFailure),
        getCertificateAssetIPAllocation(d.id).catch(partialFailure),
        getCertificateVpnCredential(d.id).catch(partialFailure),
      ]);
      setPolicyData({ active: policy?.active_policy, revisions: policy?.revisions ?? [] });
      setIp(allocation);
      setCredential(cred?.credential ?? null);
      setOneTimePassword(null);
    } catch (cause) {
      setError(requestFailureMessage(cause, "证书详情读取失败"));
    }
  };

  // 临时证书的密码由系统自动生成且不允许修改，"初始/已修改"状态对其没有
  // 意义（也不会再变化），统一显示为 "—" 并由调用方隐藏；锁定/禁用等
  // 真实状态仍然保留。
  const credentialText = (
    state?: string,
    enabled?: boolean,
    locked?: boolean,
    isTempCert?: boolean,
  ) => {
    if (locked) return "已锁定";
    if (enabled === false || state === "disabled") return "已禁用";
    if (state === "uninitialized") return "未初始化";
    if (state === "changed") return "已修改";
    if (state === "initial") return isTempCert ? "—" : "初始密码未修改";
    return "—";
  };

  const setVpnPassword = async (d: Asset, mode: "auto" | "manual", manual: string) => {
    if (mode === "manual" && manual.length < settings.password_min_length) {
      setError(`手动密码至少 ${settings.password_min_length} 位`);
      return;
    }
    setCredBusy(true);
    setError("");
    try {
      const result = await setCertificateAssetVpnPassword(
        d.id,
        mode === "manual" ? { mode, password: manual } : { mode },
      );
      if (result.password)
        setOneTimePassword({
          username: result.username,
          password: result.password,
          title: "新密码（仅本次显示）",
        });
      setPasswordModal(false);
      setManualMode(false);
      setManualPassword("");
      const cred = await getCertificateVpnCredential(d.id).catch(() => null);
      setCredential(cred?.credential ?? null);
      void refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "密码设置失败"));
    } finally {
      setCredBusy(false);
    }
  };

  const revealInitialPassword = async (d: Asset) => {
    setCredBusy(true);
    setError("");
    try {
      const result = await revealInitialCertificateAssetVpnPassword(d.id);
      const temp = isTempAsset(d);
      setOneTimePassword({
        username: result.username,
        password: result.password,
        title: temp ? "临时证书密码（可随时再次查看）" : "初始密码（仅未修改时可查看）",
        repeatable: temp,
      });
    } catch (cause) {
      setError(requestFailureMessage(cause, "初始密码读取失败"));
    } finally {
      setCredBusy(false);
    }
  };

  const doUnlockVpnCredential = async (d: Asset) => {
    setCredBusy(true);
    try {
      await unlockCertificateVpnCredential(d.id);
      const cred = await getCertificateVpnCredential(d.id).catch((cause) => {
        setError(requestFailureMessage(cause, "解锁后凭据读取失败"));
        return null;
      });
      setCredential(cred?.credential ?? null);
      void refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "解锁 VPN 凭据失败"));
    } finally {
      setCredBusy(false);
    }
  };
  const openCertAction = (asset: Asset, action: "renew" | "rotate") => {
    setConfirmCertAction({ asset, action });
    setCertActionPolicy(null);
    void getCertificateAssetRoutingPolicy(asset.id)
      .then((result) => setCertActionPolicy(result.active_policy ?? null))
      .catch(() => setCertActionPolicy(null));
  };
  const certActionInput = (action: "renew" | "rotate" | "revoke", expectedVersionId: string) => {
    if (action === "renew")
      return { expected_version_id: expectedVersionId, validity_days: renewValidityDays };
    if (action === "rotate")
      return {
        expected_version_id: expectedVersionId,
        validity_days: rotateValidityDays,
        vpn_credential_mode: rotateCredentialMode,
        vpn_password: rotateCredentialMode === "manual" ? rotatePassword : undefined,
      };
    return { expected_version_id: expectedVersionId };
  };
  const certActionBlocked = (action: "renew" | "rotate" | "revoke") => {
    const days = action === "renew" ? renewValidityDays : rotateValidityDays;
    if (!Number.isInteger(days) || days < 1 || days > 3650) return "证书有效期需为 1–3650 天";
    if (
      action === "rotate" &&
      rotateCredentialMode === "manual" &&
      rotatePassword.length < settings.password_min_length
    )
      return `手动 VPN 密码至少 ${settings.password_min_length} 位`;
    return "";
  };

  const doCertAction = async (d: Asset, action: "renew" | "rotate" | "revoke") => {
    if (!d.certificateId) {
      setError("该证书暂无可操作的证书，请先签发");
      return;
    }
    const blocked = certActionBlocked(action);
    if (blocked) {
      setError(blocked);
      return;
    }
    setError("");
    try {
      // 轮换后旧证书会保留为 revoked 历史。确认弹窗可能持有操作前的旧
      // certificate id，提交前按证书重新读取当前证书，避免操作到已淘汰证书。
      const fresh = (await listCertificateAssets()).items.find((item) => item.id === d.id);
      const currentCert = fresh?.certificate;
      if (!currentCert) {
        setError("该证书暂无可操作的证书，请先签发");
        return;
      }
      const currentAsset = {
        ...d,
        certificateId: currentCert.id,
        certStatus: currentCert.state as Asset["certStatus"],
      };
      const allowed =
        action === "renew"
          ? canRenew(currentAsset)
          : action === "rotate"
            ? canRotate(currentAsset)
            : canRevoke(currentAsset);
      if (!allowed) {
        setError("证书状态已变化，请刷新后重试");
        void refresh();
        return;
      }
      setBusy(true);
      const result = await certificateAction(d.id, action, certActionInput(action, currentCert.id));
      // 把新任务立即放入任务列表并打开任务中心，避免“点了没反应”。
      upsertOperation({
        id: result.operation_id,
        title: action === "renew" ? "证书续期" : action === "rotate" ? "证书轮换" : "证书吊销",
        category: "证书",
        target: "certificate · " + currentCert.id,
        initiator: "管理员",
        createdAt: new Date().toISOString(),
        updatedAt: new Date().toISOString(),
        status: "queued",
        currentStep: 0,
        attempts: 0,
        steps: [],
      });
      openOp(result.operation_id);
      setCenterOpen(true);
      setConfirmRevoke(undefined);
      setConfirmCertAction(undefined);
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "证书任务创建失败"));
    } finally {
      setBusy(false);
    }
  };

  const doDelete = async (d: Asset) => {
    setBusy(true);
    setError("");
    try {
      const result = await deleteCertificateAsset(d.id);
      upsertOperation({
        id: result.operation_id,
        title: "证书删除",
        category: "证书",
        target: "certificate · " + d.id,
        initiator: "管理员",
        createdAt: new Date().toISOString(),
        updatedAt: new Date().toISOString(),
        status: "queued",
        currentStep: 0,
        attempts: 0,
        steps: [],
      });
      openOp(result.operation_id);
      setCenterOpen(true);
      setConfirmDelete(undefined);
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "证书删除任务创建失败"));
    } finally {
      setBusy(false);
    }
  };

  const doDisable = async (d: Asset) => {
    setBusy(true);
    setError("");
    try {
      await disableCertificateAsset(d.id);
      await refresh();
      setConfirmDisable(undefined);
    } catch (cause) {
      setError(requestFailureMessage(cause, "证书停用失败"));
    } finally {
      setBusy(false);
    }
  };

  const doRestore = async (d: Asset) => {
    setBusy(true);
    setError("");
    try {
      await restoreCertificateAsset(d.id);
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "证书恢复失败"));
    } finally {
      setBusy(false);
    }
  };

  const doDownload = async (d: Asset) => {
    setBusy(true);
    setError("");
    try {
      const blob = await downloadCertificateAssetProfile(d.id);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = d.name + ".ovpn";
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (cause) {
      setError(requestFailureMessage(cause, "配置下载失败"));
    } finally {
      setBusy(false);
    }
  };

  const def = defaultsFrom(
    defaults,
    serverRoutes.map((r) => r.cidr),
  );
  const detailRemaining = detail?.notAfter ? remainingValidity(detail.notAfter) : null;
  const reviewResolved = useMemo(() => {
    if (reviewActiveRevision) {
      return {
        mode:
          reviewActiveRevision.mode === "full_tunnel"
            ? ("full_tunnel" as const)
            : ("split_tunnel" as const),
        inherited: reviewActiveRevision.inherited,
        routes: reviewActiveRevision.route_cidrs ?? [],
        dns: reviewActiveRevision.dns_servers ?? [],
        dnsInherited: reviewActiveRevision.inherited,
        source: (reviewActiveRevision.source === "admin_custom" ? "管理员设置" : "服务端默认") as
          | "服务端默认"
          | "管理员设置",
      };
    }
    return reviewConfig ? resolve(reviewConfig.draft, def) : null;
  }, [reviewActiveRevision, reviewConfig, def]);
  const reviewCoverage = useMemo(
    () =>
      reviewTarget && reviewConfig
        ? compareRequestedRoutes(reviewTarget.request.requested_route_cidrs ?? [], reviewResolved)
        : null,
    [reviewTarget, reviewConfig, reviewResolved],
  );
  const reviewChecks = useMemo(
    () =>
      reviewConfig
        ? precheck(reviewConfig.draft, reviewResolved, {
            defaults: def,
            allowedRoutes: defaults?.allowed_routes ?? [],
            allowedDns: defaults?.allowed_dns ?? [],
          })
        : [],
    [reviewConfig, reviewResolved, def, defaults],
  );
  const reviewPolicyBlocked = reviewConfig
    ? reviewActiveRevision
      ? !reviewResolved
      : routeErrors(reviewConfig.draft.routes, defaults?.allowed_routes ?? []).some(Boolean) ||
        reviewChecks.some((check) => check.tone === "bad") ||
        !reviewResolved
    : false;
  const reviewCoverageBlocked =
    !!reviewCoverage &&
    !!reviewConfig &&
    (reviewCoverage.status === "invalid" ||
      ((reviewCoverage.status === "partial" || reviewCoverage.status === "uncovered") &&
        !reviewConfig.coverageExceptionNote.trim()));
  const openReview = async (r: ApiCertificateRequest, action: "approve" | "reject") => {
    const rawPolicy = (r.policy ?? {}) as Record<string, unknown>;
    const resolvedForDraft: Resolved | null =
      rawPolicy.mode === "full_tunnel" || rawPolicy.mode === "split_tunnel"
        ? {
            mode: rawPolicy.mode,
            inherited: !!rawPolicy.inherited,
            routes: Array.isArray(rawPolicy.route_cidrs) ? (rawPolicy.route_cidrs as string[]) : [],
            dns: Array.isArray(rawPolicy.dns_servers) ? (rawPolicy.dns_servers as string[]) : [],
            dnsInherited: !!rawPolicy.inherited,
            source: rawPolicy.inherited ? "服务端默认" : "管理员设置",
          }
        : null;
    const draft = resolvedForDraft
      ? {
          mode: resolvedForDraft.inherited ? ("inherit" as const) : resolvedForDraft.mode,
          routes: resolvedForDraft.routes,
          dnsMode: resolvedForDraft.dnsInherited ? ("inherit" as const) : ("override" as const),
          dns: resolvedForDraft.dns,
        }
      : draftFrom();
    setReviewConfig({
      certificate_name: r.certificate_name,
      platform: r.platform || "Windows",
      validity_days: r.validity_days || 365,
      fixed_ip: r.fixed_ip || "",
      draft,
      coverageExceptionNote: r.coverage_exception_note || "",
      // 审批通过默认填写"同意"，管理员可改可清空；拒绝必须另行填写原因。
      reviewNote: action === "approve" ? "同意" : "",
    });
    setReviewTarget({ request: r, action });
    setReviewActiveRevision(null);
    setCertActionPolicy(null);
    if (r.certificate_id) {
      try {
        const result = await getCertificateAssetRoutingPolicy(r.certificate_id);
        if (result.active_policy) {
          setReviewActiveRevision(result.active_policy);
        }
      } catch {
        // 审批仍可使用申请时保存的策略草稿。
      }
    }
  };

  useEffect(() => {
    if (!requestParam || !requestsLoaded || linkedRequestHandled.current === requestParam) return;
    const match = requests.find((item) => item.id === requestParam);
    if (!match) {
      linkedRequestHandled.current = requestParam;
      setLinkedMissing(true);
      return;
    }
    linkedRequestHandled.current = requestParam;
    setLinkedMissing(false);
    if (match.state === "pending") void openReview(match, "approve");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [requestParam, requests, requestsLoaded]);
  const submitReview = () => {
    if (!reviewTarget || !reviewConfig) return;
    if (reviewTarget.action === "approve" && !reviewResolved) return;
    const policy =
      reviewTarget.action === "approve" && reviewResolved
        ? {
            mode: reviewResolved.mode,
            route_cidrs:
              reviewResolved.mode === "full_tunnel" ? [] : normalizeRoutes(reviewResolved.routes),
            dns_servers: normalizeRoutes(reviewResolved.dns),
            inherited: reviewResolved.inherited,
          }
        : undefined;
    void doReview(reviewTarget.request, reviewTarget.action, {
      review_note: reviewConfig.reviewNote,
      ...(policy
        ? {
            certificate_name: reviewConfig.certificate_name,
            platform: reviewConfig.platform,
            validity_days: reviewConfig.validity_days,
            fixed_ip: reviewConfig.fixed_ip,
            policy,
            coverage_exception_note: reviewConfig.coverageExceptionNote,
          }
        : {}),
    });
  };

  const doReview = async (
    r: ApiCertificateRequest,
    action: "approve" | "reject",
    config?: Record<string, unknown>,
  ) => {
    setBusy(true);
    setError("");
    try {
      const result = await reviewCertificateRequest(r.id, action, config);
      if (action === "approve") {
        if (result.operation_id) {
          setNotice(
            "申请已通过，已按审批后的配置自动创建签发任务；签发成功后用户可在申请界面一次性获取 VPN 密码。",
          );
        } else if (result.issue_error) {
          setError(
            "申请已通过，但自动签发任务创建失败：" +
              result.issue_error +
              "。可在证书列表手动签发。",
          );
        }
      } else {
        setNotice("申请已拒绝，审批信息已记录在证书时间线中。");
      }
      setReviewTarget(undefined);
      await loadRequests();
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "审核失败"));
    } finally {
      setBusy(false);
    }
  };

  const rows = certificates.filter(
    (d) =>
      (!q ||
        (d.name + d.certCN + d.certSerial + d.memo)
          .toLowerCase()
          .includes(q.trim().toLowerCase())) &&
      (!platform || d.platform === platform) &&
      (!status || d.certStatus === status) &&
      (!owner || ownership(d) === owner) &&
      (!ctype || d.certificateType === ctype) &&
      (!expireFrom || (!!d.notAfter && fmtDate(d.notAfter) >= expireFrom)) &&
      (!expireTo || (!!d.notAfter && fmtDate(d.notAfter) <= expireTo)) &&
      (!certOnly || dueSoon(d)),
  );
  const pendingRequests = requests.filter((r) => r.state === "pending");
  const linkedRequests = useMemo(() => {
    if (!requestParam) return requests;
    return [...requests].sort(
      (a, b) => Number(b.id === requestParam) - Number(a.id === requestParam),
    );
  }, [requests, requestParam]);
  /** 签发申请过滤：搜索（证书名/理由/用户/审批信息）+ 状态 + 申请人 + 平台。 */
  const filteredRequests = useMemo(
    () =>
      linkedRequests.filter((r) => {
        const ds = r.display_state || r.state;
        const text = (r.certificate_name + (r.reason ?? "") + (r.vpn_username ?? "") + (r.review_note ?? "")).toLowerCase();
        return (
          (!rq || text.includes(rq.trim().toLowerCase())) &&
          (!rstate || ds === rstate) &&
          (!ruser || r.user_id === ruser) &&
          (!rplatform || r.platform === rplatform)
        );
      }),
    [linkedRequests, rq, rstate, ruser, rplatform],
  );
  /** 申请人下拉选项：按当前申请数据去重，展示登录名（无账号时回退 user_id）。 */
  const requestUserOptions = useMemo(() => {
    const seen = new Map<string, string>();
    for (const r of linkedRequests)
      if (!seen.has(r.user_id))
        seen.set(r.user_id, users.find((u) => u.id === r.user_id)?.login ?? r.user_id);
    return [...seen.entries()].map(([value, label]) => ({ value, label }));
  }, [linkedRequests, users]);
  const reviewStates = useMemo(() => {
    const map = new Map<string, "pending" | "rejected">();
    const assetById = new Map(certificates.map((d) => [d.id, d]));
    for (const r of requests) {
      if (!r.certificate_id || (r.state !== "pending" && r.state !== "rejected")) continue;
      // 证书当前已有可用版本（重签/签发成功后恢复 active）时，历史申请状态不再反映证书现状：
      // 不显示「已拒绝签发」标签，也不显示重新签发按钮；签发失败保持自己的状态。
      const asset = assetById.get(r.certificate_id);
      if (asset && !["rejected", "unissued", "disabled", "failed"].includes(asset.certStatus))
        continue;
      // rejected 优先：同一证书先有 rejected 申请时，pending 不覆盖（与 reviewStateOf 行为一致）。
      if (map.get(r.certificate_id) !== "rejected")
        map.set(r.certificate_id, r.state as "pending" | "rejected");
    }
    return map;
  }, [requests, certificates]);
  const reviewStateOf = (d: Asset) => reviewStates.get(d.id);

  return (
    <>
      <PageHeader
        title="证书管理"
        desc="管理用户证书、独立证书、签发版本、网络策略与连接状态"
        actions={
          <>
            <Button icon={<RefreshCcw size={15} />} onClick={() => void refresh()}>
              刷新
            </Button>
            <Button icon={<Trash2 size={15} />} onClick={() => navigate("/admin/ops?tab=trash")}>
              回收站
            </Button>
            <Button icon={<Settings2 size={15} />} onClick={() => setTempSettingsOpen(true)}>
              临时证书配置
            </Button>
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() => setIssue({ kind: "standalone" })}
            >
              新建并签发证书
            </Button>
          </>
        }
      />
      {notice && (
        <Banner tone="ok" className="mb-4">
          {notice}
        </Banner>
      )}
      {error && (
        <Banner tone="bad" className="mb-4">
          {error}
        </Banner>
      )}
      {linkedMissing && (
        <Banner tone="warn" className="mb-4">
          对应签发申请记录不存在或已被清理，仅保留通知历史。
        </Banner>
      )}
      <div className="mb-5 overflow-auto">
        <Tabs
          className="min-w-max"
          tabs={[
            { key: "certificates", label: "证书列表", count: certificates.length },
            { key: "requests", label: "签发申请", count: pendingRequests.length },
          ]}
          value={tab}
          onChange={setTab}
        />
      </div>
      {tab === "certificates" ? (
        <Card>
          <FilterBar>
            <SearchInput
              className="w-56"
              placeholder="搜索证书 / CN / 序列号"
              value={q}
              onChange={setQ}
            />
            <Filter label="全部平台" value={platform} set={setPlatform} options={platforms} />
            <Filter
              label="全部状态"
              value={status}
              set={setStatus}
              options={(Object.keys(certStatusMeta) as CertStatus[]).map((k) => ({ value: k, label: certStatusMeta[k].label }))}
            />
            <Filter label="全部归属" value={owner} set={setOwner} options={["用户证书", "独立证书"]} />
            <Filter
              label="全部类型"
              value={ctype}
              set={setCtype}
              options={[
                { value: "normal", label: "普通证书" },
                { value: "temp", label: "临时证书" },
              ]}
            />
            <span className="text-xs text-ink-2">到期</span>
            <Input
              aria-label="到期时间下限"
              className="!w-36"
              type="date"
              value={expireFrom}
              onChange={(e) => setExpireFrom(e.target.value)}
            />
            至
            <Input
              aria-label="到期时间上限"
              className="!w-36"
              type="date"
              value={expireTo}
              onChange={(e) => setExpireTo(e.target.value)}
            />
            {certOnly && (
              <button
                className="inline-flex h-9 items-center gap-1 rounded-md border border-warn-line bg-warn-soft px-2 text-sm text-warn"
                onClick={() => setCertOnly(false)}
              >
                仅看证书到期 ✕
              </button>
            )}
            <Button
              variant="ghost"
              onClick={() => {
                setQ("");
                setPlatform("");
                setCertOnly(false);
                setStatus("");
                setOwner("");
                setCtype("");
                setExpireFrom("");
                setExpireTo("");
              }}
            >
              重置
            </Button>
          </FilterBar>
          <DataTable
            rows={rows}
            rowKey={(d) => d.id}
            state="ready"
            onRowClick={openDetail}
            pageSize={10}
            empty={<EmptyState title="没有符合条件的证书" desc="调整筛选条件或新建证书" />}
            columns={[
              {
                key: "name",
                title: "证书名称",
                sortValue: (d) => d.name,
                render: (d) => (
                  <span>
                    <span className="inline-flex items-center gap-1.5">
                      <Tag noIcon tone={isTempAsset(d) ? "warn" : "ok"}>
                        {isTempAsset(d) ? "临时" : "普通"}
                      </Tag>
                      {d.name}
                    </span>
                    <small className="block text-ink-3">
                      {certificateKind(d.platform)} · {ownership(d)}
                    </small>
                  </span>
                ),
              },
              {
                key: "owner",
                title: "归属",
                sortValue: (d) => d.userId,
                render: (d) => ownerName(d, users),
              },
              {
                key: "cn",
                title: "证书 CN",
                render: (d) =>
                  d.certCN ? <span className="font-mono text-xs">{d.certCN}</span> : "—",
              },
              {
                key: "serial",
                title: "序列号",
                render: (d) =>
                  d.certSerial ? <span className="font-mono text-xs">{d.certSerial}</span> : "—",
              },
              {
                key: "cert",
                title: "证书状态",
                render: (d) =>
                  reviewTag(reviewStateOf(d)) ??
                  (d.certStatus === "pending" ? (
                    <Tag tone="brand" icon={<Hourglass size={13} />}>
                      签发中
                    </Tag>
                  ) : (
                    <Cert d={d} />
                  )),
              },
              {
                key: "expiry",
                title: "到期时间",
                sortValue: (d) => d.notAfter || "",
                render: (d) => {
                  if (!d.notAfter) return "—";
                  const remaining = remainingValidity(d.notAfter);
                  const warning = expiring(d);
                  const hint = warning
                    ? remaining && !remaining.expired && remaining.underOneDay
                      ? remaining.text
                      : "30 天内到期"
                    : "";
                  return (
                    <span className={warning ? "text-warn" : undefined}>
                      {fmtDateTime(d.notAfter)}
                      {hint && <small className="block text-warn">{hint}</small>}
                    </span>
                  );
                },
              },
              {
                key: "vpn",
                title: "VPN 凭据",
                render: (d) =>
                  d.vpnUsername ? (
                    <span>
                      <span className="block max-w-40 truncate font-mono text-xs">
                        {d.vpnUsername}
                      </span>
                      {credentialText(
                        d.vpnCredentialState,
                        undefined,
                        d.vpnCredentialState === "locked",
                        d.certificateType === "temp",
                      ) !== "—" && (
                        <Tag
                          tone={
                            d.vpnCredentialState === "locked"
                              ? "bad"
                              : d.vpnCredentialState === "disabled" ||
                                  d.vpnCredentialState === "uninitialized" ||
                                  d.vpnCredentialState === "changed"
                                ? "warn"
                                : "ok"
                          }
                        >
                          {credentialText(
                            d.vpnCredentialState,
                            undefined,
                            d.vpnCredentialState === "locked",
                            d.certificateType === "temp",
                          )}
                        </Tag>
                      )}
                    </span>
                  ) : (
                    "—"
                  ),
              },
              {
                key: "policy",
                title: "路由策略",
                sortValue: (d) => policySortKey(d.policy),
                render: (d) => <PolicyCell policy={d.policy} />,
              },
              {
                key: "seen",
                title: "最近连接",
                sortValue: (d) => d.lastSeenAt ?? "",
                render: (d) => (d.lastSeenAt ? fmtDateTime(d.lastSeenAt) : "—"),
              },
              {
                key: "actions",
                title: "操作",
                render: (d) => (
                  <div
                    className="flex flex-wrap items-center gap-1.5"
                    onClick={(e) => e.stopPropagation()}
                  >
                    {/* 已拒绝签发：管理端主动重新签发，不依赖关联申请状态（历史申请残留时按钮不消失） */}
                    {reviewStateOf(d) === "rejected" && !isTempAsset(d) && (
                      <Button
                        size="sm"
                        variant="primary"
                        icon={<Plus size={13} />}
                        onClick={() => setIssue({ kind: "existing", certificateId: d.id })}
                      >
                        重新签发
                      </Button>
                    )}
                    {reviewStateOf(d) ? (
                      <>
                        <Button
                          size="sm"
                          variant="danger-outline"
                          icon={<Trash2 size={13} />}
                          disabled={busy || !canDelete(d)}
                          onClick={() => setConfirmDelete(d)}
                        >
                          删除
                        </Button>
                      </>
                    ) : (
                      <>
                        {/* 仅能正常连接使用（有效/即将到期）的证书提供下载；过期走续期或门户重签申请，吊销/签发失败可重新签发，停用需先恢复。 */}
                        {canDownload(d) && (
                          <Button
                            size="sm"
                            icon={<Download size={13} />}
                            disabled={
                              !d.configReady ||
                              d.vpnCredentialState === "uninitialized" ||
                              !d.vpnUsername
                            }
                            onClick={() => void doDownload(d)}
                          >
                            下载证书
                          </Button>
                        )}
                        {d.certStatus !== "revoked" && !isTempAsset(d) && (
                          <Button
                            size="sm"
                            icon={<Settings2 size={13} />}
                            onClick={() => void openPolicy(d)}
                          >
                            路由策略
                          </Button>
                        )}
                        {/* 未签发 / 已吊销 / 签发中 / 签发失败：可（重新）签发；临时证书不允许重新签发 */}
                        {!isTempAsset(d) &&
                          (d.unissued ||
                            d.certStatus === "revoked" ||
                            d.certStatus === "pending" ||
                            d.certStatus === "failed") && (
                            <Button
                              size="sm"
                              variant="primary"
                              icon={<Plus size={13} />}
                              onClick={() => setIssue({ kind: "existing", certificateId: d.id })}
                            >
                              {d.unissued ? "签发" : "重新签发"}
                            </Button>
                          )}
                        {/* 可续期 / 可轮换 / 可吊销：按状态门禁平铺；临时证书禁改/轮换 */}
                        {d.certificateId && canRenew(d) && !isTempAsset(d) && (
                          <Button
                            size="sm"
                            icon={<RotateCw size={13} />}
                            disabled={busy}
                            onClick={() => openCertAction(d, "renew")}
                          >
                            续期
                          </Button>
                        )}
                        {d.certificateId && canRotate(d) && !isTempAsset(d) && (
                          <Button
                            size="sm"
                            icon={<KeyRound size={13} />}
                            disabled={busy}
                            onClick={() => openCertAction(d, "rotate")}
                          >
                            轮换
                          </Button>
                        )}
                        {d.certificateId && canRevoke(d) && (
                          <Button
                            size="sm"
                            variant="danger-outline"
                            icon={<ShieldX size={13} />}
                            disabled={busy}
                            onClick={() => setConfirmRevoke(d)}
                          >
                            吊销
                          </Button>
                        )}
                        {/* 有证书但当前状态无任何可用操作（如签发中） */}
                        {d.certificateId &&
                          !d.unissued &&
                          d.certStatus !== "pending" &&
                          d.certStatus !== "revoked" &&
                          !canRenew(d) &&
                          !canRotate(d) &&
                          !canRevoke(d) && <span className="text-xs text-ink-3">签发中…</span>}
                        {/* 证书信息缺失：签发失败已由状态标签说明，不再重复提示 */}
                        {!d.certificateId &&
                          !d.unissued &&
                          !["revoked", "failed"].includes(d.certStatus) && (
                            <span className="text-xs text-ink-3">证书信息缺失</span>
                          )}
                        <Button
                          size="sm"
                          variant="danger-outline"
                          icon={<Trash2 size={13} />}
                          disabled={busy || !canDelete(d)}
                          title={canDelete(d) ? "删除证书" : "请先吊销或等待证书过期"}
                          onClick={() => setConfirmDelete(d)}
                        >
                          删除
                        </Button>
                      </>
                    )}
                  </div>
                ),
              },
            ]}
          />
        </Card>
      ) : (
        <Card>
          <CardHeader title="证书签发申请" desc="用户提交的证书申请，审核通过后才能签发" />
          <FilterBar>
            <SearchInput
              className="w-56"
              placeholder="搜索证书名 / 理由 / 用户 / 审批信息"
              value={rq}
              onChange={setRq}
            />
            <Filter
              label="全部状态"
              value={rstate}
              set={setRstate}
              options={[
                { value: "pending", label: "待审核" },
                { value: "issuing", label: "签发中" },
                { value: "approved", label: "已通过" },
                { value: "completed", label: "已完成" },
                { value: "issue_failed", label: "签发失败" },
                { value: "rejected", label: "已拒绝" },
              ]}
            />
            <Filter label="全部申请人" value={ruser} set={setRuser} options={requestUserOptions} />
            <Filter label="全部平台" value={rplatform} set={setRplatform} options={platforms} />
            <Button
              variant="ghost"
              onClick={() => {
                setRq("");
                setRstate("");
                setRuser("");
                setRplatform("");
              }}
            >
              重置
            </Button>
          </FilterBar>
          <DataTable
            rows={filteredRequests}
            rowKey={(r) => r.id}
            rowClassName={(r) => (r.id === requestParam ? "bg-brand-soft/40" : undefined)}
            state={requestsLoading ? "loading" : "ready"}
            onRetry={() => void loadRequests()}
            pageSize={10}
            empty={<EmptyState title="暂无证书申请" />}
            columns={[
              { key: "name", title: "证书名", render: (r) => r.certificate_name },
              { key: "platform", title: "平台", render: (r) => r.platform || "—" },
              {
                key: "user",
                title: "申请人",
                render: (r) => users.find((u) => u.id === r.user_id)?.login ?? r.user_id,
              },
              {
                key: "reason",
                title: "理由",
                render: (r) => <span className="block max-w-60 truncate">{r.reason || "—"}</span>,
              },
              {
                key: "state",
                title: "状态",
                render: (r) => {
                  const ds = r.display_state || r.state;
                  const label = requestStateLabel(ds);
                  const cls = requestStateClass(ds);
                  return <span className={cls}>{label}</span>;
                },
              },
              {
                key: "at",
                title: "提交时间",
                sortValue: (r) => r.created_at,
                render: (r) => fmtDateTime(r.created_at),
              },
              {
                key: "review_note",
                title: "审批信息",
                render: (r) =>
                  r.review_note ? (
                    <Tooltip content={r.review_note}>
                      <span className="block max-w-48 truncate">{r.review_note}</span>
                    </Tooltip>
                  ) : (
                    "—"
                  ),
              },
              {
                key: "actions",
                title: "操作",
                render: (r) =>
                  r.state === "pending" ? (
                    <div className="flex gap-1.5">
                      <Button
                        size="sm"
                        variant="primary"
                        disabled={busy}
                        onClick={() => void openReview(r, "approve")}
                      >
                        审批
                      </Button>
                      <Button
                        size="sm"
                        variant="danger-outline"
                        disabled={busy}
                        onClick={() => void openReview(r, "reject")}
                      >
                        拒绝
                      </Button>
                    </div>
                  ) : (r.display_state || r.state) === "issuing" ? (
                    <span className="text-xs text-ink-3">签发中…</span>
                  ) : (
                    "—"
                  ),
              },
            ]}
          />
        </Card>
      )}
      {detail && (
        <Drawer
          open
          onClose={() => show(undefined)}
          title={"证书详情 · " + detail.name}
          width={620}
        >
          {isTempAsset(detail) && (
            <Banner tone="warn" title="临时证书操作限制" className="mb-4">
              临时证书不允许修改名称、密码、路由策略、轮换或重签。到期后可在门户续期；管理员可吊销或删除。
            </Banner>
          )}
          <DescList
            items={[
              {
                label: "证书名称",
                value: (
                  <span className="inline-flex items-center gap-2">
                    <Tag noIcon tone={isTempAsset(detail) ? "warn" : "ok"}>
                      {isTempAsset(detail) ? "临时" : "普通"}
                    </Tag>
                    {detail.name}
                  </span>
                ),
              },
              {
                label: "平台",
                value: detail.platform + "（" + certificateKind(detail.platform) + "）",
              },
              { label: "归属", value: ownerName(detail, users) },
              { label: "证书 CN", value: detail.certCN || "—" },
              {
                label: "证书 ID",
                value: detail.certificateId ? <Mono>{detail.certificateId}</Mono> : "—",
              },
              { label: "序列号", value: detail.certSerial || "—" },
              {
                label: "证书状态",
                value:
                  reviewTag(reviewStateOf(detail)) ??
                  (detail.certStatus === "pending" ? (
                    <Tag tone="brand" icon={<Hourglass size={13} />}>
                      签发中
                    </Tag>
                  ) : (
                    <Cert d={detail} />
                  )),
              },
              {
                label: "到期时间",
                value: detail.notAfter ? (
                  <span className={expiring(detail) ? "text-warn" : undefined}>
                    {fmtDateTime(detail.notAfter, true)}
                    {detailRemaining && !detailRemaining.expired && detailRemaining.underOneDay
                      ? `（${detailRemaining.text}）`
                      : ""}
                  </span>
                ) : (
                  "—"
                ),
              },
              {
                label: "固定 IP",
                value: ip ? (ip.allocated ? (ip.address ?? "已分配") : "动态分配") : "读取中…",
              },
              { label: "配置就绪", value: detail.configReady ? "是" : "否" },
              {
                label: "最近连接",
                value: detail.lastSeenAt ? fmtDateTime(detail.lastSeenAt, true) : "—",
              },
              { label: "备注", value: detail.memo || "—" },
            ]}
          />
          <div className="mt-6 space-y-3 border-t border-line pt-4">
            <p className="text-sm font-medium">路由策略</p>
            {policyData?.active ? (
              <DescList
                items={[
                  { label: "版本", value: "v" + policyData.active.version },
                  { label: "路由模式", value: policyData.active.mode },
                  { label: "可访问网段", value: policyData.active.route_cidrs.join("、") || "无" },
                  { label: "DNS", value: policyData.active.dns_servers.join("、") || "无" },
                  { label: "来源", value: policyData.active.source },
                  {
                    label: "生效时间",
                    value: policyData.active.applied_at
                      ? fmtDateTime(policyData.active.applied_at, true)
                      : "未应用",
                  },
                ]}
              />
            ) : (
              <p className="text-sm text-ink-2">该证书暂无已应用策略。</p>
            )}
            {policyData && policyData.revisions.length > 0 && (
              <>
                <p className="text-sm font-medium">路由策略版本历史</p>
                <PolicyHistory revisions={policyData.revisions} />
              </>
            )}
          </div>
          <div className="mt-6 space-y-3 border-t border-line pt-4">
            <div className="flex items-center justify-between">
              <p className="text-sm font-medium">VPN 认证（用户名密码）</p>
              {credential?.exists &&
                !(
                  detail.certificateType === "temp" && credential.password_status === "initial"
                ) && (
                  <Tag
                    tone={
                      credential.locked
                        ? "bad"
                        : !credential.enabled
                          ? "unk"
                          : credential.password_status === "initial"
                            ? "ok"
                            : "warn"
                    }
                  >
                    {credentialText(
                      credential.password_status,
                      credential.enabled,
                      credential.locked,
                    )}
                  </Tag>
                )}
            </div>
            {credential?.exists ? (
              <DescList
                items={[
                  { label: "VPN 用户名", value: <Mono>{credential.username}</Mono> },
                  { label: "认证模式", value: "强制用户名密码" },
                  {
                    label: "密码状态",
                    value: credentialText(
                      credential.password_status,
                      credential.enabled,
                      credential.locked,
                      detail.certificateType === "temp",
                    ),
                  },
                  {
                    label: "初始密码来源",
                    value:
                      credential.initial_password_source === "auto"
                        ? "自动生成"
                        : credential.initial_password_source === "manual"
                          ? "管理员/用户手动设置"
                          : "—",
                  },
                  {
                    label: "密码状态更新时间",
                    value: credential.password_changed_at
                      ? fmtDateTime(credential.password_changed_at, true)
                      : "—",
                  },
                  {
                    label: "锁定状态",
                    value: credential.locked
                      ? "已锁定" +
                        (credential.locked_until
                          ? "（至 " + fmtDateTime(credential.locked_until, true) + "）"
                          : "")
                      : "未锁定",
                  },
                  { label: "失败次数", value: String(credential.failed_attempts) },
                  {
                    label: "最近认证成功",
                    value: credential.last_success_at
                      ? fmtDateTime(credential.last_success_at, true)
                      : "—",
                  },
                ]}
              />
            ) : (
              <p className="text-sm text-ink-2">
                该证书尚未创建 VPN 凭据。签发证书后会自动创建，或联系管理员处理。
              </p>
            )}
            {oneTimePassword && (
              <Banner tone="warn" title={oneTimePassword.title}>
                <div className="space-y-1">
                  <p>
                    用户名：<Mono>{oneTimePassword.username}</Mono>
                  </p>
                  <p>
                    密码：<Mono>{oneTimePassword.password}</Mono>
                  </p>
                  <p className="text-xs text-ink-3">
                    {oneTimePassword.repeatable
                      ? "临时证书密码由系统自动生成且不可修改，可随时再次查看。"
                      : "请立即保存；自动生成的密码不会再次展示。初始密码在未被修改前可重新查看。"}
                  </p>
                </div>
              </Banner>
            )}
            {/* 已吊销证书的凭据已禁用：读取/重置/解锁全部关闭，新凭据随重新签发产生。 */}
            {credential?.exists && detail.certStatus !== "revoked" && (
              <div className="space-y-2">
                {isTempAsset(detail) && (
                  <p className="text-xs text-ink-3">
                    临时证书密码由系统自动生成且不可修改，可反复查看。
                  </p>
                )}
                <div className="flex flex-wrap gap-2">
                  {credential.password_status === "initial" && (
                    <Button
                      size="sm"
                      loading={credBusy}
                      onClick={() => void revealInitialPassword(detail)}
                    >
                      {isTempAsset(detail) ? "查看密码" : "查看初始密码"}
                    </Button>
                  )}
                  {!isTempAsset(detail) && (
                    <>
                      <Button
                        size="sm"
                        loading={credBusy}
                        onClick={() => {
                          setPasswordModal(true);
                          setManualMode(false);
                          setManualPassword("");
                        }}
                      >
                        重置密码
                      </Button>
                      {credential.locked && (
                        <Button
                          size="sm"
                          loading={credBusy}
                          onClick={() => void doUnlockVpnCredential(detail)}
                        >
                          解锁
                        </Button>
                      )}
                    </>
                  )}
                </div>
              </div>
            )}
          </div>
          <div className="mt-6 flex flex-wrap gap-2 border-t border-line pt-4">
            <CertificateTimelineCard
              load={(signal) => getCertificateAssetTimeline(detail.id, signal)}
              label="生命周期时间线"
            />
            {reviewStateOf(detail) === "rejected" && !isTempAsset(detail) && (
              <Button
                variant="primary"
                icon={<Plus size={14} />}
                onClick={() => setIssue({ kind: "existing", certificateId: detail.id })}
              >
                重新签发
              </Button>
            )}
            {reviewStateOf(detail) ? (
              <>
                <Button
                  variant="danger-outline"
                  icon={<Trash2 size={14} />}
                  disabled={busy || !canDelete(detail)}
                  onClick={() => setConfirmDelete(detail)}
                >
                  删除证书
                </Button>
              </>
            ) : (
              <>
                {detail.certStatus === "failed" ? (
                  <>
                    {!isTempAsset(detail) && (
                      <Button
                        variant="primary"
                        icon={<Plus size={14} />}
                        onClick={() => setIssue({ kind: "existing", certificateId: detail.id })}
                      >
                        重新签发
                      </Button>
                    )}
                  </>
                ) : (
                  <>
                    {canDownload(detail) && (
                      <Button
                        icon={<Download size={14} />}
                        disabled={
                          !detail.configReady ||
                          !detail.vpnUsername ||
                          credential?.password_status === "uninitialized"
                        }
                        onClick={() => void doDownload(detail)}
                      >
                        下载证书
                      </Button>
                    )}
                    {!isTempAsset(detail) && (
                      <Button
                        icon={<Settings2 size={14} />}
                        onClick={() => void openPolicy(detail)}
                      >
                        路由策略
                      </Button>
                    )}
                    {detail.certificateId && canRenew(detail) && !isTempAsset(detail) && (
                      <Button
                        icon={<RotateCw size={14} />}
                        disabled={busy}
                        onClick={() => openCertAction(detail, "renew")}
                      >
                        续期
                      </Button>
                    )}
                    {detail.certificateId && canRotate(detail) && !isTempAsset(detail) && (
                      <Button
                        icon={<KeyRound size={14} />}
                        disabled={busy}
                        onClick={() => openCertAction(detail, "rotate")}
                      >
                        轮换
                      </Button>
                    )}
                    {detail.certificateId && canRevoke(detail) && (
                      <Button
                        variant="danger-outline"
                        icon={<ShieldX size={14} />}
                        disabled={busy}
                        onClick={() => setConfirmRevoke(detail)}
                      >
                        吊销
                      </Button>
                    )}
                    {detail.certStatus === "revoked" ? (
                      !isTempAsset(detail) && (
                        <Button
                          variant="primary"
                          icon={<Plus size={14} />}
                          onClick={() => setIssue({ kind: "existing", certificateId: detail.id })}
                        >
                          重新签发
                        </Button>
                      )
                    ) : !detail.unissued ? (
                      <Button variant="danger-outline" onClick={() => setConfirmDisable(detail)}>
                        停用证书
                      </Button>
                    ) : (
                      <Button onClick={() => void doRestore(detail)}>恢复证书</Button>
                    )}
                  </>
                )}
                <Button
                  variant="danger-outline"
                  icon={<Trash2 size={14} />}
                  disabled={busy || !canDelete(detail)}
                  onClick={() => setConfirmDelete(detail)}
                >
                  删除证书
                </Button>
              </>
            )}
          </div>
        </Drawer>
      )}
      {detail && (
        <Modal
          open={passwordModal}
          onClose={() => {
            setPasswordModal(false);
            setManualMode(false);
            setManualPassword("");
          }}
          title={"重置密码 · " + detail.name}
          width={460}
          footer={
            <>
              <Button
                onClick={() => {
                  setPasswordModal(false);
                  setManualMode(false);
                  setManualPassword("");
                }}
              >
                取消
              </Button>
              <Button
                variant="primary"
                loading={credBusy}
                disabled={manualMode && manualPassword.trim().length < 6}
                onClick={() =>
                  void setVpnPassword(detail, manualMode ? "manual" : "auto", manualPassword)
                }
              >
                重置密码
              </Button>
            </>
          }
        >
          <div className="space-y-4">
            <Banner tone="warn">
              重置后旧密码立即失效。自动生成的密码仅展示一次，请妥善保存。
            </Banner>
            <Checkbox
              checked={manualMode}
              onChange={(v) => {
                setManualMode(v);
                setManualPassword("");
              }}
              label="手动设置密码"
            />
            {manualMode ? (
              <Field label="新密码" required hint={`至少 ${settings.password_min_length} 位`}>
                <PasswordInput
                  value={manualPassword}
                  onChange={(e) => setManualPassword(e.target.value)}
                  placeholder="输入新密码"
                  autoComplete="new-password"
                />
              </Field>
            ) : (
              <p className="text-sm text-ink-2">由系统生成随机强密码，仅展示一次。</p>
            )}
          </div>
        </Modal>
      )}
      {policyOpen && (
        <PolicyAdjust
          certificateId={policyOpen.id}
          certificateName={policyOpen.name}
          current={policyData?.active}
          revisions={policyData?.revisions ?? []}
          onClose={() => {
            setPolicyOpen(undefined);
            setPolicyData(null);
            void refresh();
          }}
          onApplied={() => {
            if (policyOpen) void openPolicy(policyOpen);
          }}
        />
      )}
      <Modal
        open={!!reviewTarget}
        title={
          reviewTarget?.action === "approve"
            ? "审批证书申请 · " + reviewTarget.request.certificate_name
            : "拒绝证书申请 · " + (reviewTarget?.request.certificate_name ?? "")
        }
        width={680}
        onClose={() => setReviewTarget(undefined)}
        footer={
          <>
            <Button onClick={() => setReviewTarget(undefined)}>取消</Button>
            <Button
              variant={reviewTarget?.action === "reject" ? "danger" : "primary"}
              loading={busy}
              disabled={
                !reviewConfig ||
                // 审批信息仅拒绝时必填；通过时默认"同意"且可清空（与后端契约一致）。
                (reviewTarget?.action === "reject" &&
                  reviewConfig.reviewNote.trim().length === 0) ||
                (reviewTarget?.action === "approve" &&
                  (reviewConfig.certificate_name.trim().length < 2 ||
                    !Number.isInteger(reviewConfig.validity_days) ||
                    reviewConfig.validity_days < 1 ||
                    reviewConfig.validity_days > 3650 ||
                    reviewPolicyBlocked ||
                    reviewCoverageBlocked))
              }
              onClick={submitReview}
            >
              {reviewTarget?.action === "reject" ? "确认拒绝" : "确认审批"}
            </Button>
          </>
        }
      >
        {reviewTarget && reviewConfig && (
          <div className="space-y-4">
            {reviewTarget.action === "approve" ? (
              <>
                <Banner tone="neutral">
                  审批可修改以下全部配置项；密码配置在申请提交时冻结，管理员无法查看或修改密码内容。
                </Banner>
                <div className="rounded-md border border-line bg-subtle px-3 py-2 text-sm">
                  <p className="font-medium">密码配置（只读）</p>
                  <p>
                    方式：
                    {reviewTarget.request.vpn_credential_mode === "manual"
                      ? "用户手动设置"
                      : "系统自动生成"}
                  </p>
                  <p className="mt-1 text-xs text-ink-3">
                    密码内容不可修改；自动密码在签发成功后由用户门户一次性展示。
                  </p>
                </div>
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field label="证书名称" required>
                    <Input
                      value={reviewConfig.certificate_name}
                      onChange={(e) =>
                        setReviewConfig({ ...reviewConfig, certificate_name: e.target.value })
                      }
                    />
                  </Field>
                  <Field label="平台">
                    <Select
                      value={reviewConfig.platform}
                      onChange={(e) =>
                        setReviewConfig({ ...reviewConfig, platform: e.target.value })
                      }
                    >
                      {platforms.map((p) => (
                        <option key={p} value={p}>
                          {p}
                        </option>
                      ))}
                    </Select>
                  </Field>
                  <Field label="有效期（天）" required hint="1–3650 天">
                    <Input
                      type="number"
                      min={1}
                      max={3650}
                      value={reviewConfig.validity_days}
                      onChange={(e) =>
                        setReviewConfig({ ...reviewConfig, validity_days: Number(e.target.value) })
                      }
                    />
                  </Field>
                  <Field label="固定 VPN IP（可选）">
                    <FixedIpSelect
                      value={reviewConfig.fixed_ip}
                      onChange={(next) => setReviewConfig({ ...reviewConfig, fixed_ip: next })}
                      loadAvailable={getPoolAvailable}
                      currentIp={reviewTarget.request.requested_fixed_ip || ""}
                      currentIpLabel="申请值"
                    />
                  </Field>
                </div>
                <Field label="申请理由" hint="用户提交申请时填写，审批时不可修改">
                  <p className="rounded-md border border-line bg-subtle px-3 py-2 text-sm text-ink-2">
                    {reviewTarget.request.reason || "未填写"}
                  </p>
                </Field>
                <div className="space-y-3 rounded-md border border-line bg-subtle px-3 py-3">
                  <p className="text-sm font-medium">申请要求核对</p>
                  <div className="grid gap-2 text-xs text-ink-2 sm:grid-cols-2">
                    <p>原始固定 VPN IP：{reviewTarget.request.requested_fixed_ip || "动态分配"}</p>
                    <p>审批固定 VPN IP：{reviewConfig.fixed_ip || "动态分配"}</p>
                    <p className="sm:col-span-2">
                      原始访问网段：
                      {(reviewTarget.request.requested_route_cidrs ?? []).join("、") || "未填写"}
                    </p>
                  </div>
                  <p className="text-xs text-ink-3">
                    固定 VPN IP
                    是隧道地址，不参与访问网段覆盖判断；原始要求始终保留，审批修改不会覆盖它。
                  </p>
                  {reviewCoverage && reviewCoverage.items.length > 0 && (
                    <div className="space-y-1">
                      {(reviewCoverage.status === "covered"
                        ? ["当前审批策略已覆盖申请网段，无需重复添加"]
                        : [
                            reviewCoverage.status === "invalid"
                              ? "申请访问网段存在格式或范围错误，请修正申请或填写例外说明"
                              : "当前审批策略未完全覆盖申请网段，请调整路由策略或填写例外说明",
                          ]
                      ).map((message, index) => (
                        <p
                          key={index}
                          className={
                            reviewCoverage.status === "covered"
                              ? "text-xs text-ok"
                              : "text-xs text-warn"
                          }
                        >
                          {message}
                        </p>
                      ))}
                    </div>
                  )}
                  <Field label="未覆盖例外说明" hint="未覆盖申请网段时必须填写，审批将写入审计">
                    <Input
                      value={reviewConfig.coverageExceptionNote}
                      onChange={(e) =>
                        setReviewConfig({ ...reviewConfig, coverageExceptionNote: e.target.value })
                      }
                      placeholder="说明为何不覆盖申请的访问网段"
                    />
                  </Field>
                  {reviewCoverageBlocked && (
                    <Banner tone="warn">请调整路由策略覆盖申请网段，或填写例外说明。</Banner>
                  )}
                </div>
                <div className="space-y-3 rounded-md border border-line px-3 py-3">
                  <p className="text-sm font-medium">路由策略</p>
                  {reviewActiveRevision ? (
                    <>
                      <Banner tone="neutral">
                        当前证书已有策略版本 v{reviewActiveRevision.version}
                        ，本次签发将复用该版本；如需调整，请先通过路由策略抽屉创建新版本。
                      </Banner>
                      <PolicyFacts resolved={reviewResolved} />
                    </>
                  ) : (
                    <>
                      <p className="text-xs text-ink-3">
                        当前证书尚无策略版本；审批通过后本次配置将冻结为首个版本。
                      </p>
                      <PolicyEditor
                        draft={reviewConfig.draft}
                        onChange={(draft) => setReviewConfig({ ...reviewConfig, draft })}
                        defaults={def}
                      />
                      <PolicyFacts resolved={reviewResolved} />
                      <Prechecks checks={reviewChecks} />
                    </>
                  )}
                </div>
              </>
            ) : (
              <>
                <Banner tone="warn">
                  拒绝后证书将标记为「已拒绝签发」且不可使用；管理员可在证书列表对该证书重新签发。拒绝必须填写审批信息。
                </Banner>
                <div className="space-y-3 rounded-md border border-line bg-subtle px-3 py-3">
                  <p className="text-sm font-medium">申请信息</p>
                  <DescList
                    items={[
                      {
                        label: "类型",
                        value: reviewTarget.request.kind === "reissue" ? "证书重签" : "新增证书",
                      },
                      { label: "证书名称", value: reviewTarget.request.certificate_name },
                      { label: "平台", value: reviewTarget.request.platform || "—" },
                      { label: "申请人", value: reviewTarget.request.user_id },
                      { label: "申请理由", value: reviewTarget.request.reason || "—" },
                      {
                        label: "有效期",
                        value: reviewTarget.request.validity_days
                          ? reviewTarget.request.validity_days + " 天"
                          : "—",
                      },
                      {
                        label: "固定 VPN IP",
                        value: reviewTarget.request.requested_fixed_ip || "动态分配",
                      },
                      {
                        label: "申请网段",
                        value:
                          (reviewTarget.request.requested_route_cidrs ?? []).join("、") || "未填写",
                      },
                      {
                        label: "密码方式",
                        value:
                          reviewTarget.request.vpn_credential_mode === "manual"
                            ? "用户手动设置"
                            : "系统自动生成",
                      },
                      { label: "提交时间", value: fmtDateTime(reviewTarget.request.created_at) },
                    ]}
                  />
                </div>
              </>
            )}
            <Field
              label="审批信息"
              required={reviewTarget.action === "reject"}
              hint={
                reviewTarget.action === "reject"
                  ? "拒绝必须填写，将记录在证书时间线中"
                  : "可选，将记录在证书时间线中"
              }
              error={
                reviewTarget.action === "reject" && reviewConfig.reviewNote.trim() === ""
                  ? "拒绝申请时必须填写审批信息"
                  : null
              }
            >
              <Textarea
                value={reviewConfig.reviewNote}
                onChange={(e) => setReviewConfig({ ...reviewConfig, reviewNote: e.target.value })}
                placeholder={
                  reviewTarget.action === "reject"
                    ? "请说明拒绝原因，例如：申请信息不完整、设备用途与策略不符等"
                    : "可填写审批备注，例如：同意签发，请按申请配置执行"
                }
                rows={3}
              />
            </Field>
          </div>
        )}
      </Modal>
      {issue && (
        <IssueWizard
          preset={issue}
          onClose={() => {
            setIssue(null);
            void refresh();
          }}
        />
      )}
      <ConfirmDialog
        open={!!confirmRevoke}
        spec={{
          title: "吊销证书",
          target: confirmRevoke ? confirmRevoke.name + " · " + (confirmRevoke.certCN ?? "") : "",
          impact: [
            "吊销证书并发布 CRL，旧配置立即失效。",
            "禁用配置下载和 VPN 凭据，证书将无法使用用户名密码连接。",
            "断开该证书当前连接；任务成功受理后由后台执行。",
            "固定 IP 占用关系保留在证书记录中，不会自动释放。",
          ],
          interruption:
            "任务执行成功后该证书将失去VPN访问权限；提交任务仅表示已受理，可在任务中心查看进度。",
          danger: true,
          confirmLabel: "提交吊销任务",
        }}
        onCancel={() => setConfirmRevoke(undefined)}
        onConfirm={() => confirmRevoke && void doCertAction(confirmRevoke, "revoke")}
        busy={busy}
      />
      <ConfirmDialog
        open={!!confirmCertAction}
        spec={
          confirmCertAction?.action === "rotate"
            ? {
                title: "轮换证书",
                target: confirmCertAction
                  ? confirmCertAction.asset.name + " · " + (confirmCertAction.asset.certCN ?? "")
                  : "",
                impact: [
                  "生成新 CN 和新私钥，并按配置的有效期签发新证书。",
                  "旧证书被吊销并发布 CRL，旧配置立即失效，需重新下载新 .ovpn。",
                  "旧 CN 当前连接会断开；固定 IP 等分配关系保留在证书记录中。",
                  "VPN 密码默认保留；选择重置后旧密码立即失效，仅在有关联已批准申请时一次性投递。",
                ],
                interruption:
                  "任务成功执行后当前连接会断开；提交任务仅表示已受理，可在任务中心查看进度。",
                note: (
                  <div className="space-y-2">
                    <Banner tone="neutral">
                      续期 / 轮换复用当前路由策略版本、固定 IP 与 VPN
                      密码；只有明确选择重置密码时才替换密码。
                      {certActionPolicy
                        ? " 当前版本 v" +
                          certActionPolicy.version +
                          "：" +
                          (certActionPolicy.mode === "full_tunnel"
                            ? "转发全部 IPv4 流量"
                            : "仅转发指定网段") +
                          "。"
                        : " 当前证书暂无策略版本，签发后将冻结首个策略版本。"}
                    </Banner>
                    <Field label="证书有效期（天）" required hint="范围 1–3650 天">
                      <Input
                        type="number"
                        min={1}
                        max={3650}
                        value={rotateValidityDays}
                        onChange={(e) => setRotateValidityDays(Number(e.target.value))}
                      />
                    </Field>
                    <Field label="VPN 密码" hint="默认保留当前密码；重置时旧密码立即失效">
                      <Select
                        value={rotateCredentialMode}
                        onChange={(e) =>
                          setRotateCredentialMode(e.target.value as "keep" | "auto" | "manual")
                        }
                      >
                        <option value="keep">保留当前密码</option>
                        <option value="auto">自动生成新密码</option>
                        <option value="manual">管理员手动输入新密码</option>
                      </Select>
                    </Field>
                    {rotateCredentialMode === "manual" && (
                      <Field
                        label="新密码"
                        required
                        error={
                          rotatePassword && rotatePassword.length < settings.password_min_length
                            ? `密码至少 ${settings.password_min_length} 位`
                            : null
                        }
                        hint="明文不会写入任务输入或审计，持久凭据仅保存哈希"
                      >
                        <Input
                          type="password"
                          value={rotatePassword}
                          onChange={(e) => setRotatePassword(e.target.value)}
                          autoComplete="new-password"
                          placeholder={`请输入至少 ${settings.password_min_length} 位密码`}
                        />
                      </Field>
                    )}
                  </div>
                ),
                confirmLabel: "提交轮换任务",
              }
            : {
                title: "续期证书",
                target: confirmCertAction
                  ? confirmCertAction.asset.name + " · " + (confirmCertAction.asset.certCN ?? "")
                  : "",
                impact: [
                  "仅在证书已过期后可续期；旧证书已被服务器拒绝，旧配置失效。",
                  "同一 CN 重新签发，保留当前私钥和 VPN 密码；证书序列号、fingerprint 和到期时间会更新。",
                  "续期成功后需下载新配置并重新导入客户端才能连接。",
                ],
                interruption: "不会自动断线；提交任务仅表示已受理，可在任务中心查看进度。",
                note: (
                  <Field label="证书有效期（天）" required hint="范围 1–3650 天">
                    <Input
                      type="number"
                      min={1}
                      max={3650}
                      value={renewValidityDays}
                      onChange={(e) => setRenewValidityDays(Number(e.target.value))}
                    />
                  </Field>
                ),
                confirmLabel: "提交续期任务",
              }
        }
        onCancel={() => setConfirmCertAction(undefined)}
        onConfirm={() =>
          confirmCertAction && void doCertAction(confirmCertAction.asset, confirmCertAction.action)
        }
        blocked={confirmCertAction ? certActionBlocked(confirmCertAction.action) : ""}
        busy={busy}
      />
      <ConfirmDialog
        open={!!confirmDelete}
        spec={{
          title: "删除证书",
          target: confirmDelete ? confirmDelete.name : "",
          impact: [
            "证书及 VPN 凭据立即停用，所有仍有效的证书由后台逐张吊销。",
            "后台将断开连接并发布 CRL；全部成功后证书才进入回收站。",
            "恢复后证书仍保持停用，需重新签发证书才能连接。",
            "固定 IP 占用关系保留在证书记录中，不会自动释放。",
          ],
          interruption: "提交任务仅表示已受理；证书删除由后台任务执行，可在任务中心查看进度。",
          danger: true,
          confirmLabel: "提交删除任务",
        }}
        onCancel={() => setConfirmDelete(undefined)}
        onConfirm={() => confirmDelete && void doDelete(confirmDelete)}
        blocked={confirmDelete && !canDelete(confirmDelete) ? "请等待证书当前证书任务完成" : ""}
        busy={busy}
      />
      <TempCertificateSettingsDialog
        open={tempSettingsOpen}
        onClose={() => setTempSettingsOpen(false)}
        onSaved={() => void refresh()}
      />
      <ConfirmDialog
        open={!!confirmDisable}
        spec={{
          title: "停用证书",
          target: confirmDisable ? confirmDisable.name : "",
          impact: ["证书标记为停用，配置下载将被拒绝。", "可随时恢复。"],
          confirmLabel: "确认停用",
        }}
        onCancel={() => setConfirmDisable(undefined)}
        onConfirm={() => confirmDisable && void doDisable(confirmDisable)}
        busy={busy}
      />
    </>
  );
}
