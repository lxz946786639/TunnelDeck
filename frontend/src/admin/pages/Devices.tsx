import { useEffect, useMemo, useState } from "react";
import { Ban, Download, Hourglass, Plus, RefreshCcw, Settings2, ShieldX, RotateCw, KeyRound, Copy, Check, Trash2 } from "lucide-react";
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
  Tooltip,
} from "../../ds/primitives";
import { Banner, EmptyState } from "../../ds/feedback";
import { Tag } from "../../ds/status";
import { Cert, expiring, canRenew, canRotate, canRevoke, canDelete, Filter, useInventory, type Account, type Asset } from "../Inventory";
import { ConfirmDialog, Drawer, Modal } from "../../ds/overlay";
import { DataTable, FilterBar } from "../../ds/table";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import { useOps, useRefreshOnOpsComplete } from "../../state/ops";
import { useRouter } from "../../lib/router";
import IssueWizard, { type IssuePreset } from "../IssueWizard";
import { PolicyAdjust, PolicyHistory } from "../PolicyForm";
import {
  certificateAction,
  createDevice,
  deleteDevice,
  disableDevice,
  downloadDeviceProfile,
  getDeviceIPAllocation,
  getDeviceRoutingPolicy,
  getDeviceVpnCredential,
  listDeviceRequests,
  listDevices,
  revealInitialDeviceVpnPassword,
  restoreDevice,
  reviewDeviceRequest,
  setDeviceVpnPassword,
  unlockDeviceVpnCredential,
} from "../../api/admin";
import type { ApiDeviceRequest, ApiPolicyRevision, ApiVpnCredential } from "../../api/types";
import { useConfig } from "../ConfigStore";
import { useSystemSettings } from "../../state/systemSettings";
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
const deviceKind = (p: string) => (["iOS", "Android"].includes(p) ? "移动设备" : "计算机");
const ownership = (d: Asset) => (d.userId ? "用户设备" : "独立设备");

const policyModeLabel = (mode?: string) => (mode === "full_tunnel" ? "全流量" : mode === "split_tunnel" ? "指定网段" : "");
const policySortKey = (policy?: { mode: string }) => {
  if (!policy) return "zz";
  return policy.mode === "full_tunnel" ? "a" : "b";
};

/** 列表行的路由策略概况：模式 + 网段数；悬停显示完整网段与 DNS。完整配置见「路由策略」抽屉。 */
function PolicyCell({ policy }: { policy?: { mode: string; route_cidrs: string[]; dns_servers: string[]; inherited: boolean } }) {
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
  d.userId ? (users.find((u) => u.id === d.userId)?.login ?? "未知用户") : "独立设备";
/** 设备关联的待审批/已拒绝申请状态（无关联申请时为 undefined）。 */
const reviewStateOf = (d: Asset, requests: ApiDeviceRequest[]): "pending" | "rejected" | undefined => {
  for (const r of requests) {
    if (r.device_id !== d.id || (r.state !== "pending" && r.state !== "rejected")) continue;
    return r.state as "pending" | "rejected";
  }
  return undefined;
};

/** 设备申请状态中文标签（含服务端派生的 display_state）。 */
const requestStateLabel = (state: string) =>
  state === "pending" ? "待审核"
  : state === "issuing" ? "签发中"
  : state === "approved" ? "已通过"
  : state === "completed" ? "已完成"
  : state === "issue_failed" ? "签发失败"
  : state === "rejected" ? "已拒绝"
  : state;

/** 设备申请状态文字颜色。 */
const requestStateClass = (state: string) =>
  state === "pending" ? "text-warn"
  : state === "issuing" ? "text-brand"
  : state === "approved" || state === "completed" ? "text-ok"
  : state === "issue_failed" ? "text-bad"
  : "text-ink-3";

/** 待审批/已拒绝申请的证书状态标签；无关联申请时返回 undefined。 */
const reviewTag = (state?: "pending" | "rejected") =>
  state === "pending" ? (
    <Tag tone="brand" icon={<Hourglass size={13} />}>待审批签发</Tag>
  ) : state === "rejected" ? (
    <Tag tone="unk" icon={<Ban size={13} />}>已拒绝签发</Tag>
  ) : undefined;

export default function Devices() {
  const { users, devices, refresh } = useInventory();
  const { defaults } = useConfig();
  const settings = useSystemSettings();
  const { openOp, upsertOperation, setCenterOpen } = useOps();
  const [tab, setTab] = useState<"devices" | "requests">("devices");
  const [q, setQ] = useState("");
  const [platform, setPlatform] = useState("");
  const [certOnly, setCertOnly] = useState(false);
  const [detail, show] = useState<Asset>();
  const [policyOpen, setPolicyOpen] = useState<Asset>();
  const [policyData, setPolicyData] = useState<{ active?: ApiPolicyRevision; revisions: ApiPolicyRevision[] } | null>(null);
  const [ip, setIp] = useState<{ allocated: boolean; address?: string } | null>(null);
  const [issue, setIssue] = useState<IssuePreset | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [createName, setCreateName] = useState("");
  const [createPlatform, setCreatePlatform] = useState("Windows");
  const [createUser, setCreateUser] = useState("");
  const [createNote, setCreateNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [credential, setCredential] = useState<ApiVpnCredential | null>(null);
  const [oneTimePassword, setOneTimePassword] = useState<{ username: string; password: string; title: string } | null>(null);
  const [credBusy, setCredBusy] = useState(false);
  const [passwordModal, setPasswordModal] = useState(false);
  const [manualMode, setManualMode] = useState(false);
  const [manualPassword, setManualPassword] = useState("");
  const [reviewTarget, setReviewTarget] = useState<{ request: ApiDeviceRequest; action: "approve" | "reject" }>();
  const [reviewActiveRevision, setReviewActiveRevision] = useState<ApiPolicyRevision | null>(null);
  const [reviewConfig, setReviewConfig] = useState<{
    device_name: string;
    platform: string;
    reason: string;
    validity_days: number;
    fixed_ip: string;
    draft: PolicyDraft;
    coverageExceptionNote: string;
  }>();
  const [error, setError] = useState("");
  const [confirmRevoke, setConfirmRevoke] = useState<Asset>();
  const [confirmCertAction, setConfirmCertAction] = useState<{ asset: Asset; action: "renew" | "rotate" }>();
  const [renewValidityDays, setRenewValidityDays] = useState(365);
  const [rotateValidityDays, setRotateValidityDays] = useState(365);
  const [rotateCredentialMode, setRotateCredentialMode] = useState<"keep" | "auto" | "manual">("keep");
  const [rotatePassword, setRotatePassword] = useState("");
  const [certActionPolicy, setCertActionPolicy] = useState<ApiPolicyRevision | null>(null);
  const [confirmDisable, setConfirmDisable] = useState<Asset>();
  const [confirmDelete, setConfirmDelete] = useState<Asset>();

  const [copied, setCopied] = useState<string>();
  const [notice, setNotice] = useState("");
  const [requests, setRequests] = useState<ApiDeviceRequest[]>([]);
  const [requestsLoading, setRequestsLoading] = useState(false);

  const loadRequests = async () => {
    setRequestsLoading(true);
    try {
      const result = await listDeviceRequests();
      setRequests(result.items);
    } catch (cause) {
      setRequests([]);
      setError(requestFailureMessage(cause, "设备申请列表读取失败"));
    } finally {
      setRequestsLoading(false);
    }
  };
  useRefreshOnOpsComplete(() => loadRequests());
  // 设备列表与签发申请列表共用申请数据：设备列表依据关联申请判定
  // 「待审批签发 / 已拒绝签发」，因此进入页面即加载，切换 tab 也刷新。
  useEffect(() => {
    void loadRequests();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab]);
  // ?cert=1 deep link from the alert center: focus the device list on
  // certificates that are about to expire.
  const certParam = new URLSearchParams(useRouter().path.split("?")[1] ?? "").get("cert") || "";
  useEffect(() => {
    if (!certParam) return;
    setTab("devices");
    setCertOnly(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [certParam]);

  const openPolicy = async (d: Asset) => {
    setPolicyData(null);
    setPolicyOpen(d);
    try {
      const policy = await getDeviceRoutingPolicy(d.id);
      setPolicyData({ active: policy?.active_policy, revisions: policy?.revisions ?? [] });
    } catch (cause) {
      setPolicyData({ revisions: [] });
      setError(requestFailureMessage(cause, "设备策略读取失败"));
    }
  };

  const openDetail = async (d: Asset) => {
    show(d);
    setPolicyData(null);
    setIp(null);
    // 先清空上一台设备的凭据状态，避免详情加载期间残留显示。
    setCredential(null);
    setOneTimePassword(null);
    setPasswordModal(false);
    setManualMode(false);
    setManualPassword("");
    try {
      const partialFailure = (cause: unknown) => {
        setError(requestFailureMessage(cause, "部分设备详情读取失败"));
        return null;
      };
      const [policy, allocation, cred] = await Promise.all([
        getDeviceRoutingPolicy(d.id).catch(partialFailure),
        getDeviceIPAllocation(d.id).catch(partialFailure),
        getDeviceVpnCredential(d.id).catch(partialFailure),
      ]);
      setPolicyData({ active: policy?.active_policy, revisions: policy?.revisions ?? [] });
      setIp(allocation);
      setCredential(cred?.credential ?? null);
      setOneTimePassword(null);
    } catch (cause) {
      setError(requestFailureMessage(cause, "设备详情读取失败"));
    }
  };

  const credentialText = (state?: string, enabled?: boolean, locked?: boolean) => {
    if (locked) return "已锁定";
    if (enabled === false || state === "disabled") return "已禁用";
    if (state === "uninitialized") return "未初始化";
    if (state === "changed") return "已修改";
    if (state === "initial") return "初始密码未修改";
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
      const result = await setDeviceVpnPassword(d.id, mode === "manual" ? { mode, password: manual } : { mode });
      if (result.password) setOneTimePassword({ username: result.username, password: result.password, title: "新密码（仅本次显示）" });
      setPasswordModal(false);
      setManualMode(false);
      setManualPassword("");
      const cred = await getDeviceVpnCredential(d.id).catch(() => null);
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
      const result = await revealInitialDeviceVpnPassword(d.id);
      setOneTimePassword({ username: result.username, password: result.password, title: "初始密码（仅未修改时可查看）" });
    } catch (cause) {
      setError(requestFailureMessage(cause, "初始密码读取失败"));
    } finally {
      setCredBusy(false);
    }
  };

  const doUnlockVpnCredential = async (d: Asset) => {
    setCredBusy(true);
    try {
      await unlockDeviceVpnCredential(d.id);
      const cred = await getDeviceVpnCredential(d.id).catch((cause) => {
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
  const doCreate = async () => {
    if (busy || createName.trim().length < 2) return;
    setBusy(true);
    setError("");
    try {
      await createDevice({
        user_id: createUser || null,
        name: createName.trim(),
        platform: createPlatform,
        note: createNote,
      });
      await refresh();
      setCreateOpen(false);
      setCreateName("");
      setCreateNote("");
      setCreateUser("");
    } catch (cause) {
      setError(requestFailureMessage(cause, "设备创建失败"));
    } finally {
      setBusy(false);
    }
  };

  const openCertAction = (asset: Asset, action: "renew" | "rotate") => {
    setConfirmCertAction({ asset, action });
    setCertActionPolicy(null);
    void getDeviceRoutingPolicy(asset.id)
      .then((result) => setCertActionPolicy(result.active_policy ?? null))
      .catch(() => setCertActionPolicy(null));
  };
  const certActionInput = (action: "renew" | "rotate" | "revoke") => {
    if (action === "renew") return { validity_days: renewValidityDays };
    if (action === "rotate")
      return {
        validity_days: rotateValidityDays,
        vpn_credential_mode: rotateCredentialMode,
        vpn_password: rotateCredentialMode === "manual" ? rotatePassword : undefined,
      };
    return undefined;
  };
  const certActionBlocked = (action: "renew" | "rotate" | "revoke") => {
    const days = action === "renew" ? renewValidityDays : rotateValidityDays;
    if (!Number.isInteger(days) || days < 1 || days > 3650) return "证书有效期需为 1–3650 天";
    if (action === "rotate" && rotateCredentialMode === "manual" && rotatePassword.length < settings.password_min_length)
      return `手动 VPN 密码至少 ${settings.password_min_length} 位`;
    return "";
  };

  const doCertAction = async (d: Asset, action: "renew" | "rotate" | "revoke") => {
    if (!d.certificateId) {
      setError("该设备暂无可操作的证书，请先签发");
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
      // certificate id，提交前按设备重新读取当前证书，避免操作到已淘汰证书。
      const fresh = (await listDevices()).items.find((item) => item.id === d.id);
      const currentCert = fresh?.certificate;
      if (!currentCert) {
        setError("该设备暂无可操作的证书，请先签发");
        return;
      }
      const currentAsset = { ...d, certificateId: currentCert.id, certStatus: currentCert.state as Asset["certStatus"] };
      const allowed = action === "renew" ? canRenew(currentAsset) : action === "rotate" ? canRotate(currentAsset) : canRevoke(currentAsset);
      if (!allowed) {
        setError("证书状态已变化，请刷新后重试");
        void refresh();
        return;
      }
      setBusy(true);
      const result = await certificateAction(currentCert.id, action, certActionInput(action));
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
      const result = await deleteDevice(d.id);
      upsertOperation({
        id: result.operation_id,
        title: "设备删除",
        category: "设备",
        target: "device · " + d.id,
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
      setError(requestFailureMessage(cause, "设备删除任务创建失败"));
    } finally {
      setBusy(false);
    }
  };

  const doDisable = async (d: Asset) => {
    setBusy(true);
    setError("");
    try {
      await disableDevice(d.id);
      await refresh();
      setConfirmDisable(undefined);
    } catch (cause) {
      setError(requestFailureMessage(cause, "设备停用失败"));
    } finally {
      setBusy(false);
    }
  };

  const doRestore = async (d: Asset) => {
    setBusy(true);
    setError("");
    try {
      await restoreDevice(d.id);
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "设备恢复失败"));
    } finally {
      setBusy(false);
    }
  };

  const doDownload = async (d: Asset) => {
    setBusy(true);
    setError("");
    try {
      const blob = await downloadDeviceProfile(d.id);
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

  const def = defaultsFrom(defaults);
  const reviewResolved = useMemo(() => {
    if (reviewActiveRevision) {
      return {
        mode: reviewActiveRevision.mode === "full_tunnel" ? "full_tunnel" as const : "split_tunnel" as const,
        inherited: reviewActiveRevision.inherited,
        routes: reviewActiveRevision.route_cidrs ?? [],
        dns: reviewActiveRevision.dns_servers ?? [],
        dnsInherited: reviewActiveRevision.inherited,
        dhcp: reviewActiveRevision.bypass_dhcp,
        source: (reviewActiveRevision.source === "admin_custom" ? "管理员设置" : "服务端默认") as "服务端默认" | "管理员设置",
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
  const reviewCoverageBlocked = !!reviewCoverage && !!reviewConfig &&
    (reviewCoverage.status === "invalid" ||
      ((reviewCoverage.status === "partial" || reviewCoverage.status === "uncovered") && !reviewConfig.coverageExceptionNote.trim()));
  const openReview = async (r: ApiDeviceRequest, action: "approve" | "reject") => {
    if (action === "reject") {
      void doReview(r, "reject");
      return;
    }
    const rawPolicy = (r.policy ?? {}) as Record<string, unknown>;
    const resolvedForDraft: Resolved | null =
      rawPolicy.mode === "full_tunnel" || rawPolicy.mode === "split_tunnel"
        ? {
            mode: rawPolicy.mode,
            inherited: !!rawPolicy.inherited,
            routes: Array.isArray(rawPolicy.route_cidrs) ? (rawPolicy.route_cidrs as string[]) : [],
            dns: Array.isArray(rawPolicy.dns_servers) ? (rawPolicy.dns_servers as string[]) : [],
            dnsInherited: !!rawPolicy.inherited,
            dhcp: !!rawPolicy.bypass_dhcp,
            source: rawPolicy.inherited ? "服务端默认" : "管理员设置",
          }
        : null;
    const draft = resolvedForDraft
      ? {
          mode: resolvedForDraft.inherited ? "inherit" as const : resolvedForDraft.mode,
          routes: resolvedForDraft.routes,
          dnsMode: resolvedForDraft.dnsInherited ? "inherit" as const : "override" as const,
          dns: resolvedForDraft.dns,
          dhcp: resolvedForDraft.dhcp,
        }
      : draftFrom();
    setReviewConfig({
      device_name: r.device_name,
      platform: r.platform || "Windows",
      reason: r.reason || "",
      validity_days: r.validity_days || 365,
      fixed_ip: r.fixed_ip || "",
      draft,
      coverageExceptionNote: r.coverage_exception_note || "",
    });
    setReviewTarget({ request: r, action });
    setReviewActiveRevision(null);
    setCertActionPolicy(null);
    if (r.device_id) {
      try {
        const result = await getDeviceRoutingPolicy(r.device_id);
        if (result.active_policy) {
          setReviewActiveRevision(result.active_policy);
        }
      } catch {
        // 审批仍可使用申请时保存的策略草稿。
      }
    }
  };

  const submitReview = () => {
    if (!reviewTarget || !reviewConfig || !reviewResolved) return;
    const policy = {
      mode: reviewResolved.mode,
      route_cidrs: reviewResolved.mode === "full_tunnel" ? [] : normalizeRoutes(reviewResolved.routes),
      dns_servers: normalizeRoutes(reviewResolved.dns),
      bypass_dhcp: reviewResolved.dhcp,
      inherited: reviewResolved.inherited,
    };
    void doReview(reviewTarget.request, reviewTarget.action, {
      device_name: reviewConfig.device_name,
      platform: reviewConfig.platform,
      reason: reviewConfig.reason,
      validity_days: reviewConfig.validity_days,
      fixed_ip: reviewConfig.fixed_ip,
      policy,
      coverage_exception_note: reviewConfig.coverageExceptionNote,
    });
  };

  const doReview = async (r: ApiDeviceRequest, action: "approve" | "reject", config?: Record<string, unknown>) => {
    setBusy(true);
    setError("");
    try {
      const result = await reviewDeviceRequest(r.id, action, config);
      if (action === "approve") {
        if (result.operation_id) {
          setNotice("申请已通过，已按审批后的配置自动创建签发任务；签发成功后用户可在申请界面一次性获取 VPN 密码。");
        } else if (result.issue_error) {
          setError("申请已通过，但自动签发任务创建失败：" + result.issue_error + "。可在设备列表手动签发。");
        }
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

  const rows = devices.filter(
    (d) =>
      (!q || (d.name + d.certCN + d.certSerial + d.memo).toLowerCase().includes(q.trim().toLowerCase())) &&
      (!platform || d.platform === platform) &&
      (!certOnly || expiring(d)),
  );
  const pendingRequests = requests.filter((r) => r.state === "pending");
  const reviewStates = useMemo(() => {
    const map = new Map<string, "pending" | "rejected">();
    for (const r of requests) {
      if (!r.device_id || (r.state !== "pending" && r.state !== "rejected")) continue;
      map.set(r.device_id, r.state as "pending" | "rejected");
    }
    return map;
  }, [requests]);
  const reviewStateOf = (d: Asset) => reviewStates.get(d.id);

  return (
    <>
      <PageHeader
        title="设备与证书"
        desc="用户设备、OpenVPN 客户端证书、固定 IP 与签发任务"
        actions={
          <>
            <Button icon={<RefreshCcw size={15} />} onClick={() => void refresh()}>
              刷新
            </Button>
            <Button variant="primary" icon={<Plus size={15} />} onClick={() => setCreateOpen(true)}>
              新建设备
            </Button>
          </>
        }
      />
      {notice && <Banner tone="ok" className="mb-4">{notice}</Banner>}
      {error && <Banner tone="bad" className="mb-4">{error}</Banner>}
      <div className="mb-5 overflow-auto">
        <Tabs
          className="min-w-max"
          tabs={[
            { key: "devices", label: "设备列表", count: devices.length },
            { key: "requests", label: "签发申请", count: pendingRequests.length },
          ]}
          value={tab}
          onChange={setTab}
        />
      </div>
      {tab === "devices" ? (
        <Card>
          <FilterBar>
            <SearchInput className="w-56" placeholder="搜索设备 / CN / 序列号" value={q} onChange={setQ} />
            <Filter label="全部平台" value={platform} set={setPlatform} options={platforms} />
            {certOnly && (
              <button
                className="inline-flex h-9 items-center gap-1 rounded-md border border-warn-line bg-warn-soft px-2 text-sm text-warn"
                onClick={() => setCertOnly(false)}
              >
                仅看证书到期 ✕
              </button>
            )}
            <Button variant="ghost" onClick={() => { setQ(""); setPlatform(""); setCertOnly(false); }}>
              重置
            </Button>
          </FilterBar>
          <DataTable
            rows={rows}
            rowKey={(d) => d.id}
            state="ready"
            onRowClick={openDetail}
            pageSize={10}
            empty={<EmptyState title="没有符合条件的设备" desc="调整筛选条件或新建设备" />}
            columns={[
              { key: "name", title: "设备名称", sortValue: (d) => d.name, render: (d) => (
                <span>
                  {d.name}
                  <small className="block text-ink-3">{deviceKind(d.platform)} · {ownership(d)}</small>
                </span>
              ) },
              { key: "owner", title: "归属", sortValue: (d) => d.userId, render: (d) => ownerName(d, users) },
              { key: "cn", title: "证书 CN", render: (d) => (d.certCN ? <span className="font-mono text-xs">{d.certCN}</span> : "—") },
              { key: "serial", title: "序列号", render: (d) => (d.certSerial ? <span className="font-mono text-xs">{d.certSerial}</span> : "—") },
              {
                key: "cert",
                title: "证书状态",
                render: (d) =>
                  reviewTag(reviewStateOf(d)) ?? (
                    d.certStatus === "pending" ? <Tag tone="brand" icon={<Hourglass size={13} />}>签发中</Tag> : <Cert d={d} />
                  ),
              },
              {
                key: "expiry",
                title: "到期时间",
                sortValue: (d) => d.notAfter || "",
                render: (d) =>
                  d.notAfter ? (
                    <span className={expiring(d) ? "text-warn" : undefined}>
                      {fmtDateTime(d.notAfter)}
                      {expiring(d) && <small className="block text-warn">30 天内到期</small>}
                    </span>
                  ) : (
                    "—"
                  ),
              },
              {
                key: "vpn",
                title: "VPN 凭据",
                render: (d) =>
                  d.vpnUsername ? (
                    <span>
                      <span className="block max-w-40 truncate font-mono text-xs">{d.vpnUsername}</span>
                      <Tag tone={d.vpnCredentialState === "locked" ? "bad" : d.vpnCredentialState === "disabled" || d.vpnCredentialState === "uninitialized" || d.vpnCredentialState === "changed" ? "warn" : "ok"}>
                        {credentialText(d.vpnCredentialState, undefined, d.vpnCredentialState === "locked")}
                      </Tag>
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
                  <div className="flex flex-wrap items-center gap-1.5" onClick={(e) => e.stopPropagation()}>
                    {reviewStateOf(d) ? (
                      <Button size="sm" variant="danger-outline" icon={<Trash2 size={13} />} disabled={busy || !canDelete(d)} onClick={() => setConfirmDelete(d)}>
                        删除
                      </Button>
                    ) : (
                      <>
                    <Button
                      size="sm"
                      icon={<Download size={13} />}
                      disabled={!d.configReady || d.vpnCredentialState === "uninitialized" || !d.vpnUsername}
                      onClick={() => void doDownload(d)}
                    >
                      下载证书
                    </Button>
                    <Button size="sm" icon={<Settings2 size={13} />} onClick={() => void openPolicy(d)}>
                      路由策略
                    </Button>
                    {/* 未签发 / 已吊销 / 签发中：可（重新）签发 */}
                    {(d.unissued || d.certStatus === "revoked" || d.certStatus === "pending") && (
                      <Button size="sm" variant="primary" icon={<Plus size={13} />} onClick={() => setIssue({ kind: "existing", deviceId: d.id })}>
                        {d.unissued ? "签发" : "重新签发"}
                      </Button>
                    )}
                    {/* 可续期 / 可轮换 / 可吊销：按状态门禁平铺 */}
                    {d.certificateId && canRenew(d) && (
                      <Button size="sm" icon={<RotateCw size={13} />} disabled={busy} onClick={() => openCertAction(d, "renew")}>
                        续期
                      </Button>
                    )}
                    {d.certificateId && canRotate(d) && (
                      <Button size="sm" icon={<KeyRound size={13} />} disabled={busy} onClick={() => openCertAction(d, "rotate")}>
                        轮换
                      </Button>
                    )}
                    {d.certificateId && canRevoke(d) && (
                      <Button size="sm" variant="danger-outline" icon={<ShieldX size={13} />} disabled={busy} onClick={() => setConfirmRevoke(d)}>
                        吊销
                      </Button>
                    )}
                    {/* 有证书但当前状态无任何可用操作（如签发中） */}
                    {d.certificateId && !d.unissued && d.certStatus !== "pending" && d.certStatus !== "revoked" && !canRenew(d) && !canRotate(d) && !canRevoke(d) && (
                      <span className="text-xs text-ink-3">签发中…</span>
                    )}
                    {/* 证书信息缺失 */}
                    {!d.certificateId && !d.unissued && d.certStatus !== "revoked" && (
                      <span className="text-xs text-ink-3">证书信息缺失</span>
                    )}
                    <Button size="sm" variant="danger-outline" icon={<Trash2 size={13} />} disabled={busy || !canDelete(d)} title={canDelete(d) ? "删除设备" : "请先吊销或等待证书过期"} onClick={() => setConfirmDelete(d)}>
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
          <CardHeader title="设备签发申请" desc="用户提交的设备申请，审核通过后才能签发" />
          <DataTable
            rows={requests}
            rowKey={(r) => r.id}
            state={requestsLoading ? "loading" : "ready"}
            onRetry={() => void loadRequests()}
            pageSize={10}
            empty={<EmptyState title="暂无设备申请" />}
            columns={[
              { key: "name", title: "设备名", render: (r) => r.device_name },
              { key: "platform", title: "平台", render: (r) => r.platform || "—" },
              { key: "user", title: "申请人", render: (r) => users.find((u) => u.id === r.user_id)?.login ?? r.user_id },
              { key: "reason", title: "理由", render: (r) => <span className="block max-w-60 truncate">{r.reason || "—"}</span> },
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
              { key: "at", title: "提交时间", sortValue: (r) => r.created_at, render: (r) => fmtDateTime(r.created_at) },
              {
                key: "actions",
                title: "操作",
                render: (r) =>
                  r.state === "pending" ? (
                    <div className="flex gap-1.5">
                      <Button size="sm" variant="primary" disabled={busy} onClick={() => void openReview(r, "approve")}>
                        审批
                      </Button>
                      <Button size="sm" variant="danger-outline" disabled={busy} onClick={() => void openReview(r, "reject")}>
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
        <Drawer open onClose={() => show(undefined)} title={"设备详情 · " + detail.name} width={620}>
          <DescList
            items={[
              { label: "设备名称", value: detail.name },
              { label: "平台", value: detail.platform + "（" + deviceKind(detail.platform) + "）" },
              { label: "归属", value: ownerName(detail, users) },
              { label: "证书 CN", value: detail.certCN || "—" },
              { label: "证书 ID", value: detail.certificateId ? <Mono>{detail.certificateId}</Mono> : "—" },
              { label: "序列号", value: detail.certSerial || "—" },
              {
                label: "证书状态",
                value: reviewTag(reviewStateOf(detail)) ?? (
                  detail.certStatus === "pending" ? <Tag tone="brand" icon={<Hourglass size={13} />}>签发中</Tag> : <Cert d={detail} />
                ),
              },
              { label: "到期时间", value: detail.notAfter ? <span className={expiring(detail) ? "text-warn" : undefined}>{fmtDateTime(detail.notAfter, true)}</span> : "—" },
              { label: "固定 IP", value: ip ? (ip.allocated ? ip.address ?? "已分配" : "动态分配") : "读取中…" },
              { label: "配置就绪", value: detail.configReady ? "是" : "否" },
              { label: "最近连接", value: detail.lastSeenAt ? fmtDateTime(detail.lastSeenAt, true) : "—" },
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
                  { label: "DHCP 兼容", value: policyData.active.bypass_dhcp ? "启用" : "未启用" },
                  { label: "来源", value: policyData.active.source },
                  { label: "生效时间", value: policyData.active.applied_at ? fmtDateTime(policyData.active.applied_at, true) : "未应用" },
                ]}
              />
            ) : (
              <p className="text-sm text-ink-2">该设备暂无已应用策略。</p>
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
              {credential?.exists && (
                <Tag tone={credential.locked ? "bad" : !credential.enabled ? "unk" : credential.password_status === "initial" ? "ok" : "warn"}>
                  {credentialText(credential.password_status, credential.enabled, credential.locked)}
                </Tag>
              )}
            </div>
            {credential?.exists ? (
              <DescList
                items={[
                  { label: "VPN 用户名", value: <Mono>{credential.username}</Mono> },
                  { label: "认证模式", value: "强制用户名密码" },
                  { label: "密码状态", value: credentialText(credential.password_status, credential.enabled, credential.locked) },
                  { label: "初始密码来源", value: credential.initial_password_source === "auto" ? "自动生成" : credential.initial_password_source === "manual" ? "管理员/用户手动设置" : "—" },
                  { label: "密码状态更新时间", value: credential.password_changed_at ? fmtDateTime(credential.password_changed_at, true) : "—" },
                  { label: "锁定状态", value: credential.locked ? "已锁定" + (credential.locked_until ? "（至 " + fmtDateTime(credential.locked_until, true) + "）" : "") : "未锁定" },
                  { label: "失败次数", value: String(credential.failed_attempts) },
                  { label: "最近认证成功", value: credential.last_success_at ? fmtDateTime(credential.last_success_at, true) : "—" },
                ]}
              />
            ) : (
              <p className="text-sm text-ink-2">该设备尚未创建 VPN 凭据。签发证书后会自动创建，或联系管理员处理。</p>
            )}
            {oneTimePassword && (
              <Banner tone="warn" title={oneTimePassword.title}>
                <div className="space-y-1">
                  <p>用户名：<Mono>{oneTimePassword.username}</Mono></p>
                  <p>密码：<Mono>{oneTimePassword.password}</Mono></p>
                  <p className="text-xs text-ink-3">请立即保存；自动生成的密码不会再次展示。初始密码在未被修改前可重新查看。</p>
                </div>
              </Banner>
            )}
            {credential?.exists && (
            <div className="flex flex-wrap gap-2">
              {credential.password_status === "initial" && (
                <Button size="sm" loading={credBusy} onClick={() => void revealInitialPassword(detail)}>
                  查看初始密码
                </Button>
              )}
              <Button
                size="sm"
                loading={credBusy}
                onClick={() => { setPasswordModal(true); setManualMode(false); setManualPassword(""); }}
              >
                重置密码
              </Button>
              {credential.locked && (
                <Button size="sm" loading={credBusy} onClick={() => void doUnlockVpnCredential(detail)}>
                  解锁
                </Button>
              )}
            </div>
            )}
          </div>
          <div className="mt-6 flex flex-wrap gap-2 border-t border-line pt-4">
            {reviewStateOf(detail) ? (
              <Button variant="danger-outline" icon={<Trash2 size={14} />} disabled={busy || !canDelete(detail)} onClick={() => setConfirmDelete(detail)}>
                删除设备
              </Button>
            ) : (
              <>
                <Button icon={<Download size={14} />} disabled={!detail.configReady || !detail.vpnUsername || credential?.password_status === "uninitialized"} onClick={() => void doDownload(detail)}>
                  下载证书
                </Button>
                <Button icon={<Settings2 size={14} />} onClick={() => void openPolicy(detail)}>
                  路由策略
                </Button>
                {detail.certificateId && canRenew(detail) && (
                  <Button icon={<RotateCw size={14} />} disabled={busy} onClick={() => openCertAction(detail, "renew")}>
                    续期
                  </Button>
                )}
                {detail.certificateId && canRotate(detail) && (
                  <Button icon={<KeyRound size={14} />} disabled={busy} onClick={() => openCertAction(detail, "rotate")}>
                    轮换
                  </Button>
                )}
                {detail.certificateId && canRevoke(detail) && (
                  <Button variant="danger-outline" icon={<ShieldX size={14} />} disabled={busy} onClick={() => setConfirmRevoke(detail)}>
                    吊销
                  </Button>
                )}
                {!detail.unissued && detail.certStatus !== "revoked" ? (
                  <Button variant="danger-outline" onClick={() => setConfirmDisable(detail)}>
                    停用设备
                  </Button>
                ) : (
                  <Button onClick={() => void doRestore(detail)}>恢复设备</Button>
                )}
              </>
            )}
          </div>
        </Drawer>
      )}
      {detail && (
        <Modal
          open={passwordModal}
          onClose={() => { setPasswordModal(false); setManualMode(false); setManualPassword(""); }}
          title={"重置密码 · " + detail.name}
          width={460}
          footer={
            <>
              <Button onClick={() => { setPasswordModal(false); setManualMode(false); setManualPassword(""); }}>取消</Button>
              <Button
                variant="primary"
                loading={credBusy}
                disabled={manualMode && manualPassword.trim().length < 6}
                onClick={() => void setVpnPassword(detail, manualMode ? "manual" : "auto", manualPassword)}
              >
                重置密码
              </Button>
            </>
          }
        >
          <div className="space-y-4">
            <Banner tone="warn">重置后旧密码立即失效。自动生成的密码仅展示一次，请妥善保存。</Banner>
            <Checkbox
              checked={manualMode}
              onChange={(v) => { setManualMode(v); setManualPassword(""); }}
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
          deviceId={policyOpen.id}
          deviceName={policyOpen.name}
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
        title={reviewTarget?.action === "approve" ? "审批设备申请 · " + reviewTarget.request.device_name : "拒绝设备申请"}
        width={680}
        onClose={() => setReviewTarget(undefined)}
        footer={
          <>
            <Button onClick={() => setReviewTarget(undefined)}>取消</Button>
            <Button
              variant="primary"
              loading={busy}
              disabled={!reviewConfig || reviewConfig.device_name.trim().length < 2 || !Number.isInteger(reviewConfig.validity_days) || reviewConfig.validity_days < 1 || reviewConfig.validity_days > 3650 || reviewPolicyBlocked || reviewCoverageBlocked}
              onClick={submitReview}
            >
              确认审批
            </Button>
          </>
        }
      >
        {reviewTarget && reviewConfig && (
          <div className="space-y-4">
            <Banner tone="neutral">审批可修改以下全部配置项；密码配置在申请提交时冻结，管理员无法查看或修改密码内容。</Banner>
            <div className="rounded-md border border-line bg-subtle px-3 py-2 text-sm">
              <p className="font-medium">密码配置（只读）</p>
              <p>方式：{reviewTarget.request.vpn_credential_mode === "manual" ? "用户手动设置" : "系统自动生成"}</p>
              <p className="mt-1 text-xs text-ink-3">密码内容不可修改；自动密码在签发成功后由用户门户一次性展示。</p>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label="设备名称" required>
                <Input value={reviewConfig.device_name} onChange={(e) => setReviewConfig({ ...reviewConfig, device_name: e.target.value })} />
              </Field>
              <Field label="平台">
                <Select value={reviewConfig.platform} onChange={(e) => setReviewConfig({ ...reviewConfig, platform: e.target.value })}>
                  {platforms.map((p) => <option key={p} value={p}>{p}</option>)}
                </Select>
              </Field>
              <Field label="有效期（天）" required hint="1–3650 天">
                <Input type="number" min={1} max={3650} value={reviewConfig.validity_days} onChange={(e) => setReviewConfig({ ...reviewConfig, validity_days: Number(e.target.value) })} />
              </Field>
              <Field label="固定 VPN IP（可选）">
                <Input value={reviewConfig.fixed_ip} onChange={(e) => setReviewConfig({ ...reviewConfig, fixed_ip: e.target.value })} placeholder="留空为动态分配" />
              </Field>
            </div>
            <Field label="申请理由">
              <Input value={reviewConfig.reason} onChange={(e) => setReviewConfig({ ...reviewConfig, reason: e.target.value })} />
            </Field>
            <div className="space-y-3 rounded-md border border-line bg-subtle px-3 py-3">
              <p className="text-sm font-medium">申请要求核对</p>
              <div className="grid gap-2 text-xs text-ink-2 sm:grid-cols-2">
                <p>原始固定 VPN IP：{reviewTarget.request.requested_fixed_ip || "动态分配"}</p>
                <p>审批固定 VPN IP：{reviewConfig.fixed_ip || "动态分配"}</p>
                <p className="sm:col-span-2">原始访问网段：{(reviewTarget.request.requested_route_cidrs ?? []).join("、") || "未填写"}</p>
              </div>
              <p className="text-xs text-ink-3">固定 VPN IP 是隧道地址，不参与访问网段覆盖判断；原始要求始终保留，审批修改不会覆盖它。</p>
              {reviewCoverage && reviewCoverage.items.length > 0 && (
                <div className="space-y-1">
                  {(reviewCoverage.status === "covered"
                      ? ["当前审批策略已覆盖申请网段，无需重复添加"]
                      : [reviewCoverage.status === "invalid" ? "申请访问网段存在格式或范围错误，请修正申请或填写例外说明" : "当前审批策略未完全覆盖申请网段，请调整路由策略或填写例外说明"]).map((message, index) => (
                    <p key={index} className={reviewCoverage.status === "covered" ? "text-xs text-ok" : "text-xs text-warn"}>{message}</p>
                  ))}
                </div>
              )}
              <Field label="未覆盖例外说明" hint="未覆盖申请网段时必须填写，审批将写入审计">
                <Input value={reviewConfig.coverageExceptionNote} onChange={(e) => setReviewConfig({ ...reviewConfig, coverageExceptionNote: e.target.value })} placeholder="说明为何不覆盖申请的访问网段" />
              </Field>
              {reviewCoverageBlocked && <Banner tone="warn">请调整路由策略覆盖申请网段，或填写例外说明。</Banner>}
            </div>
            <div className="space-y-3 rounded-md border border-line px-3 py-3">
              <p className="text-sm font-medium">路由策略</p>
              {reviewActiveRevision ? (
                <>
                  <Banner tone="neutral">当前设备已有策略版本 v{reviewActiveRevision.version}，本次签发将复用该版本；如需调整，请先通过路由策略抽屉创建新版本。</Banner>
                  <PolicyFacts resolved={reviewResolved} />
                </>
              ) : (
                <>
                  <p className="text-xs text-ink-3">当前设备尚无策略版本；审批通过后本次配置将冻结为首个版本。</p>
                  <PolicyEditor draft={reviewConfig.draft} onChange={(draft) => setReviewConfig({ ...reviewConfig, draft })} defaults={def} />
                  <PolicyFacts resolved={reviewResolved} />
                  <Prechecks checks={reviewChecks} />
                </>
              )}
            </div>
          </div>
        )}
      </Modal>
      {issue && <IssueWizard preset={issue} onClose={() => { setIssue(null); void refresh(); }} />}
      <Modal
        open={createOpen}
        title="新建设备"
        onClose={() => setCreateOpen(false)}
        footer={
          <>
            <Button onClick={() => setCreateOpen(false)}>取消</Button>
            <Button variant="primary" loading={busy} disabled={createName.trim().length < 2} onClick={() => void doCreate()}>
              创建
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label="设备名称" required>
            <Input value={createName} onChange={(e) => setCreateName(e.target.value)} placeholder="例如：办公笔记本" />
          </Field>
          <Field label={<span className="inline-flex items-center gap-1.5">平台 <Tag tone="neutral">标签</Tag></span>} hint="平台仅用于管理分类、筛选与审计，不限制证书使用；证书不能限制平台。">
            <Select value={createPlatform} onChange={(e) => setCreatePlatform(e.target.value)}>
              {platforms.map((p) => (
                <option key={p} value={p}>
                  {p}
                </option>
              ))}
            </Select>
          </Field>
          <Field label="归属用户（可选，留空为独立设备）">
            <Select value={createUser} onChange={(e) => setCreateUser(e.target.value)}>
              <option value="">独立设备</option>
              {users.map((u) => (
                <option key={u.id} value={u.id}>
                  {u.login}（{u.displayName}）
                </option>
              ))}
            </Select>
          </Field>
          <Field label="备注">
            <Input value={createNote} onChange={(e) => setCreateNote(e.target.value)} />
          </Field>
        </div>
      </Modal>
      <ConfirmDialog
        open={!!confirmRevoke}
        spec={{
          title: "吊销证书",
          target: confirmRevoke ? confirmRevoke.name + " · " + (confirmRevoke.certCN ?? "") : "",
          impact: [
            "吊销证书并发布 CRL，旧配置立即失效。",
            "禁用配置下载和 VPN 凭据，设备将无法使用用户名密码连接。",
            "断开该证书当前连接；任务成功受理后由后台执行。",
            "固定 IP 占用关系保留在设备记录中，不会自动释放。",
          ],
          interruption: "任务执行成功后该设备将失去VPN访问权限；提交任务仅表示已受理，可在任务中心查看进度。",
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
                target: confirmCertAction ? confirmCertAction.asset.name + " · " + (confirmCertAction.asset.certCN ?? "") : "",
                impact: [
                  "生成新 CN 和新私钥，并按配置的有效期签发新证书。",
                  "旧证书被吊销并发布 CRL，旧配置立即失效，需重新下载新 .ovpn。",
                  "旧 CN 当前连接会断开；固定 IP 等分配关系保留在设备记录中。",
                  "VPN 密码默认保留；选择重置后旧密码立即失效，仅在有关联已批准申请时一次性投递。",
                ],
                interruption: "任务成功执行后当前连接会断开；提交任务仅表示已受理，可在任务中心查看进度。",
                note: (
                  <div className="space-y-2">
                    <Banner tone="neutral">
                      续期 / 轮换复用当前路由策略版本、固定 IP 与 VPN 密码；只有明确选择重置密码时才替换密码。
                      {certActionPolicy ? " 当前版本 v" + certActionPolicy.version + "：" + (certActionPolicy.mode === "full_tunnel" ? "转发全部 IPv4 流量" : "仅转发指定网段") + "。" : " 当前设备暂无策略版本，签发后将冻结首个策略版本。"}
                    </Banner>
                    <Field label="证书有效期（天）" required hint="范围 1–3650 天">
                      <Input type="number" min={1} max={3650} value={rotateValidityDays} onChange={(e) => setRotateValidityDays(Number(e.target.value))} />
                    </Field>
                    <Field label="VPN 密码" hint="默认保留当前密码；重置时旧密码立即失效">
                      <Select value={rotateCredentialMode} onChange={(e) => setRotateCredentialMode(e.target.value as "keep" | "auto" | "manual")}>
                        <option value="keep">保留当前密码</option>
                        <option value="auto">自动生成新密码</option>
                        <option value="manual">管理员手动输入新密码</option>
                      </Select>
                    </Field>
                    {rotateCredentialMode === "manual" && (
                      <Field label="新密码" required error={rotatePassword && rotatePassword.length < settings.password_min_length ? `密码至少 ${settings.password_min_length} 位` : null} hint="明文不会写入任务输入或审计，持久凭据仅保存哈希">
                        <Input type="password" value={rotatePassword} onChange={(e) => setRotatePassword(e.target.value)} autoComplete="new-password" placeholder={`请输入至少 ${settings.password_min_length} 位密码`} />
                      </Field>
                    )}
                  </div>
                ),
                confirmLabel: "提交轮换任务",
              }
            : {
                title: "续期证书",
                target: confirmCertAction ? confirmCertAction.asset.name + " · " + (confirmCertAction.asset.certCN ?? "") : "",
                impact: [
                  "同一 CN 重新签发，保留当前私钥和 VPN 密码。",
                  "证书序列号、fingerprint 和到期时间会更新。",
                  "当前连接不会自动断开，但需下载新配置并替换客户端证书后重连。",
                ],
                interruption: "不会自动断线；提交任务仅表示已受理，可在任务中心查看进度。",
                note: (
                  <Field label="证书有效期（天）" required hint="范围 1–3650 天">
                    <Input type="number" min={1} max={3650} value={renewValidityDays} onChange={(e) => setRenewValidityDays(Number(e.target.value))} />
                  </Field>
                ),
                confirmLabel: "提交续期任务",
              }
        }
        onCancel={() => setConfirmCertAction(undefined)}
        onConfirm={() => confirmCertAction && void doCertAction(confirmCertAction.asset, confirmCertAction.action)}
        blocked={confirmCertAction ? certActionBlocked(confirmCertAction.action) : ""}
        busy={busy}
      />
      <ConfirmDialog
        open={!!confirmDelete}
        spec={{
          title: "删除设备",
          target: confirmDelete ? confirmDelete.name : "",
          impact: [
            "仅未签发、已过期或已吊销证书的设备可删除；有效证书需先吊销或等待过期。",
            "删除任务不会自动吊销证书，也不会发布 CRL；请先自行处理有效证书。",
            "设备将被软删除并从列表隐藏，VPN 凭据被禁用，证书与审计历史保留。",
            "固定 IP 占用关系保留在设备记录中，不会自动释放。",
          ],
          interruption: "提交任务仅表示已受理；设备删除由后台任务执行，可在任务中心查看进度。",
          danger: true,
          confirmLabel: "提交删除任务",
        }}
        onCancel={() => setConfirmDelete(undefined)}
        onConfirm={() => confirmDelete && void doDelete(confirmDelete)}
        blocked={confirmDelete && !canDelete(confirmDelete) ? "请先吊销或等待证书过期" : ""}
        busy={busy}
      />
      <ConfirmDialog
        open={!!confirmDisable}
        spec={{
          title: "停用设备",
          target: confirmDisable ? confirmDisable.name : "",
          impact: ["设备标记为停用，配置下载将被拒绝。", "可随时恢复。"],
          confirmLabel: "确认停用",
        }}
        onCancel={() => setConfirmDisable(undefined)}
        onConfirm={() => confirmDisable && void doDisable(confirmDisable)}
        busy={busy}
      />
    </>
  );
}
