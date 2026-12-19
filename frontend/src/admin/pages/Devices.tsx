import { useEffect, useState } from "react";
import { Download, Plus, RefreshCcw, Settings2, ShieldX, RotateCw, KeyRound, ChevronDown, Copy, Check } from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
  DescList,
  Field,
  Mono,
  PageHeader,
  Input,
  SearchInput,
  Select,
  Tabs,
} from "../../ds/primitives";
import { Banner, EmptyState } from "../../ds/feedback";
import { Tag } from "../../ds/status";
import { Cert, expiring, canRenew, canRotate, canRevoke, Filter, useInventory, type Account, type Asset } from "../Inventory";
import { ConfirmDialog, Drawer, Modal, Popover } from "../../ds/overlay";
import { DataTable, FilterBar } from "../../ds/table";
import { fmtDateTime } from "../../lib/format";
import { useOps } from "../../state/ops";
import IssueWizard, { type IssuePreset } from "../IssueWizard";
import { PolicyAdjust, PolicyHistory } from "../PolicyForm";
import {
  certificateAction,
  createDevice,
  disableDevice,
  downloadDeviceProfile,
  getDeviceIPAllocation,
  getDeviceRoutingPolicy,
  getDeviceVpnCredential,
  listDeviceRequests,
  resetDeviceVpnPassword,
  restoreDevice,
  reviewDeviceRequest,
  setDeviceVpnCredentialEnabled,
  unlockDeviceVpnCredential,
} from "../../api/admin";
import type { ApiDeviceRequest, ApiPolicyRevision, ApiVpnCredential } from "../../api/types";

const platforms = ["Windows", "macOS", "Linux", "iOS", "Android"];
const deviceKind = (p: string) => (["iOS", "Android"].includes(p) ? "移动设备" : "计算机");
const ownership = (d: Asset) => (d.userId ? "用户设备" : "独立设备");
const ownerName = (d: Asset, users: Account[]) =>
  d.userId ? (users.find((u) => u.id === d.userId)?.login ?? "未知用户") : "独立设备";
const deviceState = (d: Asset) =>
  d.failed ? "异常" : d.certStatus === "revoked" ? "已停用" : d.unissued ? "待配置" : "已登记";

export default function Devices() {
  const { users, devices, refresh } = useInventory();
  const { openOp, upsertOperation, setCenterOpen } = useOps();
  const [tab, setTab] = useState<"devices" | "requests">("devices");
  const [q, setQ] = useState("");
  const [platform, setPlatform] = useState("");
  const [state, setState] = useState("");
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
  const [oneTimePassword, setOneTimePassword] = useState<{ username: string; password: string } | null>(null);
  const [credBusy, setCredBusy] = useState(false);
  const [error, setError] = useState("");
  const [confirmRevoke, setConfirmRevoke] = useState<Asset>();
  const [confirmCertAction, setConfirmCertAction] = useState<{ asset: Asset; action: "renew" | "rotate" }>();
  const [confirmDisable, setConfirmDisable] = useState<Asset>();
  const [certMenuFor, setCertMenuFor] = useState<string>();
  const [copied, setCopied] = useState<string>();
  const [notice, setNotice] = useState("");
  const [requests, setRequests] = useState<ApiDeviceRequest[]>([]);
  const [requestsLoading, setRequestsLoading] = useState(false);

  const loadRequests = async () => {
    setRequestsLoading(true);
    try {
      const result = await listDeviceRequests();
      setRequests(result.items);
    } catch {
      setRequests([]);
    } finally {
      setRequestsLoading(false);
    }
  };
  useEffect(() => {
    if (tab === "requests") void loadRequests();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab]);

  const openDetail = async (d: Asset) => {
    show(d);
    setPolicyData(null);
    setIp(null);
    try {
      const [policy, allocation, cred] = await Promise.all([
        getDeviceRoutingPolicy(d.id).catch(() => null),
        getDeviceIPAllocation(d.id).catch(() => null),
        getDeviceVpnCredential(d.id).catch(() => null),
      ]);
      setPolicyData({ active: policy?.active_policy, revisions: policy?.revisions ?? [] });
      setIp(allocation);
      setCredential(cred?.credential ?? null);
      setOneTimePassword(null);
    } catch {
      /* 详情加载失败不阻塞展示 */
    }
  };

  const doResetVpnPassword = async (d: Asset) => {
    setCredBusy(true);
    try {
      const result = await resetDeviceVpnPassword(d.id);
      setOneTimePassword({ username: result.username, password: result.password });
      const cred = await getDeviceVpnCredential(d.id).catch(() => null);
      setCredential(cred?.credential ?? null);
    } catch {
      /* 重置失败时保持现有状态 */
    } finally {
      setCredBusy(false);
    }
  };

  const doToggleVpnCredential = async (d: Asset, enabled: boolean) => {
    setCredBusy(true);
    try {
      await setDeviceVpnCredentialEnabled(d.id, enabled);
      const cred = await getDeviceVpnCredential(d.id).catch(() => null);
      setCredential(cred?.credential ?? null);
    } catch {
      /* 切换失败时保持现有状态 */
    } finally {
      setCredBusy(false);
    }
  };

  const doUnlockVpnCredential = async (d: Asset) => {
    setCredBusy(true);
    try {
      await unlockDeviceVpnCredential(d.id);
      const cred = await getDeviceVpnCredential(d.id).catch(() => null);
      setCredential(cred?.credential ?? null);
    } catch {
      /* 解锁失败时保持现有状态 */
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
      setError(cause instanceof Error ? cause.message : "设备创建失败");
    } finally {
      setBusy(false);
    }
  };

  const doCertAction = async (d: Asset, action: "renew" | "rotate" | "revoke") => {
    if (!d.certificateId) {
      setError("该设备暂无可操作的证书，请先签发");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const result = await certificateAction(d.certificateId, action);
      // 把新任务立即放入任务列表并打开任务中心，避免“点了没反应”。
      upsertOperation({
        id: result.operation_id,
        title: action === "renew" ? "证书续期" : action === "rotate" ? "证书轮换" : "证书吊销",
        category: "证书",
        target: "certificate · " + d.certificateId,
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
      setCertMenuFor(undefined);
      await refresh();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "证书任务创建失败");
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
      setError(cause instanceof Error ? cause.message : "设备停用失败");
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
      setError(cause instanceof Error ? cause.message : "设备恢复失败");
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
      setError(cause instanceof Error ? cause.message : "配置下载失败");
    } finally {
      setBusy(false);
    }
  };

  const doReview = async (r: ApiDeviceRequest, action: "approve" | "reject") => {
    setBusy(true);
    setError("");
    try {
      const result = await reviewDeviceRequest(r.id, action);
      if (action === "approve") {
        if (result.operation_id) {
          setNotice("申请已通过，已自动创建签发任务；签发成功后用户可在申请界面一次性获取 VPN 密码。");
        } else if (result.issue_error) {
          setError("申请已通过，但自动签发任务创建失败：" + result.issue_error + "。可在设备列表手动签发。");
        }
      }
      await loadRequests();
      await refresh();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "审核失败");
    } finally {
      setBusy(false);
    }
  };

  const rows = devices.filter(
    (d) =>
      (!q || (d.name + d.certCN + d.certSerial + d.memo).toLowerCase().includes(q.trim().toLowerCase())) &&
      (!platform || d.platform === platform) &&
      (!state || deviceState(d) === state),
  );
  const pendingRequests = requests.filter((r) => r.state === "pending");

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
            <Filter
              label="全部状态"
              value={state}
              set={setState}
              options={["已登记", "待配置", "已停用", "异常"]}
            />
            <Button variant="ghost" onClick={() => { setQ(""); setPlatform(""); setState(""); }}>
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
              { key: "cert", title: "证书状态", render: (d) => <Cert d={d} /> },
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
                      <Tag tone={d.vpnCredentialState === "locked" ? "bad" : d.vpnCredentialState === "disabled" ? "unk" : d.vpnCredentialState === "must_reset" ? "warn" : "ok"}>
                        {d.vpnCredentialState === "locked" ? "已锁定" : d.vpnCredentialState === "disabled" ? "已禁用" : d.vpnCredentialState === "must_reset" ? "待重置" : "已启用"}
                      </Tag>
                    </span>
                  ) : (
                    "—"
                  ),
              },
              { key: "state", title: "设备状态", render: (d) => deviceState(d) },
              {
                key: "ip",
                title: "固定 IP",
                render: (d) => d.fixedIp ?? "动态",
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
                  <div className="relative flex flex-wrap items-center gap-1.5" onClick={(e) => e.stopPropagation()}>
                    <Button size="sm" icon={<Download size={13} />} disabled={!d.configReady} onClick={() => void doDownload(d)}>
                      下载
                    </Button>
                    <Button size="sm" icon={<Settings2 size={13} />} onClick={() => setPolicyOpen(d)}>
                      策略
                    </Button>
                    <Button
                      size="sm"
                      onClick={() => setCertMenuFor(certMenuFor === d.id ? undefined : d.id)}
                      aria-label="证书操作"
                    >
                      证书操作
                      <ChevronDown size={13} />
                    </Button>
                    <Popover open={certMenuFor === d.id} onClose={() => setCertMenuFor(undefined)} className="w-44">
                      {/* 未签发 / 已吊销 / 签发中：只能（重新）签发 */}
                      {(d.unissued || d.certStatus === "revoked" || d.certStatus === "pending") && d.certificateId !== undefined && (
                        <button
                          className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-sm text-ink hover:bg-subtle"
                          onClick={() => {
                            setCertMenuFor(undefined);
                            setIssue({ kind: "existing", deviceId: d.id });
                          }}
                        >
                          <Plus size={13} />
                          {d.unissued ? "签发" : "重新签发"}
                        </button>
                      )}
                      {/* 可续期 / 可轮换 / 可吊销：按状态门禁显示 */}
                      {d.certificateId && (canRenew(d) || canRotate(d) || canRevoke(d)) && (
                        <>
                          {canRenew(d) && (
                            <button
                              className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-sm text-ink hover:bg-subtle disabled:opacity-50"
                              disabled={busy}
                              onClick={() => {
                                setCertMenuFor(undefined);
                                setConfirmCertAction({ asset: d, action: "renew" });
                              }}
                            >
                              <RotateCw size={13} />
                              续期
                            </button>
                          )}
                          {canRotate(d) && (
                            <button
                              className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-sm text-ink hover:bg-subtle disabled:opacity-50"
                              disabled={busy}
                              onClick={() => {
                                setCertMenuFor(undefined);
                                setConfirmCertAction({ asset: d, action: "rotate" });
                              }}
                            >
                              <KeyRound size={13} />
                              轮换
                            </button>
                          )}
                          {canRevoke(d) && (
                            <button
                              className="flex w-full items-center gap-2 rounded-md px-2.5 py-1.5 text-left text-sm text-bad hover:bg-bad-soft disabled:opacity-50"
                              disabled={busy}
                              onClick={() => {
                                setCertMenuFor(undefined);
                                setConfirmRevoke(d);
                              }}
                            >
                              <ShieldX size={13} />
                              吊销
                            </button>
                          )}
                        </>
                      )}
                      {/* 有证书但当前状态无任何可用操作 */}
                      {d.certificateId && !d.unissued && !canRenew(d) && !canRotate(d) && !canRevoke(d) && (
                        <p className="px-2.5 py-1.5 text-xs text-ink-3">当前状态无可执行操作</p>
                      )}
                      {/* 已吊销：提示重新签发 */}
                      {d.certStatus === "revoked" && (
                        <p className="px-2.5 py-1 text-xs text-ink-3">证书已吊销，如需继续请重新签发</p>
                      )}
                      {/* 证书信息缺失 */}
                      {!d.certificateId && !d.unissued && (
                        <p className="px-2.5 py-1.5 text-xs text-ink-3">证书信息缺失，无法操作</p>
                      )}
                    </Popover>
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
                render: (r) => (
                  <span className={r.state === "pending" ? "text-warn" : r.state === "approved" ? "text-ok" : "text-ink-3"}>
                    {r.state === "pending" ? "待审核" : r.state === "approved" ? "已通过" : r.state === "rejected" ? "已拒绝" : r.state}
                  </span>
                ),
              },
              { key: "at", title: "提交时间", sortValue: (r) => r.created_at, render: (r) => fmtDateTime(r.created_at) },
              {
                key: "actions",
                title: "操作",
                render: (r) =>
                  r.state === "pending" ? (
                    <div className="flex gap-1.5">
                      <Button size="sm" variant="primary" disabled={busy} onClick={() => void doReview(r, "approve")}>
                        通过
                      </Button>
                      <Button size="sm" variant="danger-outline" disabled={busy} onClick={() => void doReview(r, "reject")}>
                        拒绝
                      </Button>
                    </div>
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
              { label: <span className="inline-flex items-center gap-1.5">平台 <Tag tone="neutral">标签</Tag></span>, value: detail.platform + "（" + deviceKind(detail.platform) + "）" },
              { label: "归属", value: ownerName(detail, users) },
              { label: "证书 CN", value: detail.certCN || "—" },
              { label: "证书 ID", value: detail.certificateId ? <Mono>{detail.certificateId}</Mono> : "—" },
              { label: "序列号", value: detail.certSerial || "—" },
              { label: "证书状态", value: <Cert d={detail} /> },
              { label: "到期时间", value: detail.notAfter ? <span className={expiring(detail) ? "text-warn" : undefined}>{fmtDateTime(detail.notAfter, true)}</span> : "—" },
              { label: "设备状态", value: deviceState(detail) },
              { label: "固定 IP", value: ip ? (ip.allocated ? ip.address ?? "已分配" : "动态分配") : "读取中…" },
              { label: "配置就绪", value: detail.configReady ? "是" : "否" },
              { label: "最近连接", value: detail.lastSeenAt ? fmtDateTime(detail.lastSeenAt, true) : "—" },
              { label: "备注", value: detail.memo || "—" },
            ]}
          />
          <div className="mt-6 space-y-3 border-t border-line pt-4">
            <p className="text-sm font-medium">当前策略</p>
            {policyData?.active ? (
              <DescList
                items={[
                  { label: "版本", value: "v" + policyData.active.version },
                  { label: "模式", value: policyData.active.mode },
                  { label: "路由", value: policyData.active.route_cidrs.join("、") || "无" },
                  { label: "DNS", value: policyData.active.dns_servers.join("、") || "无" },
                  { label: "来源", value: policyData.active.source },
                ]}
              />
            ) : (
              <p className="text-sm text-ink-2">该设备暂无已应用策略。</p>
            )}
            {policyData && policyData.revisions.length > 0 && (
              <>
                <p className="text-sm font-medium">策略版本历史</p>
                <PolicyHistory revisions={policyData.revisions} />
              </>
            )}
          </div>
          <div className="mt-6 space-y-3 border-t border-line pt-4">
            <div className="flex items-center justify-between">
              <p className="text-sm font-medium">VPN 认证（用户名密码）</p>
              {credential?.exists && (
                <Tag tone={credential.enabled ? (credential.locked ? "bad" : credential.must_reset ? "warn" : "ok") : "unk"}>
                  {credential.locked ? "已锁定" : credential.enabled ? (credential.must_reset ? "待重置" : "已启用") : "已禁用"}
                </Tag>
              )}
            </div>
            {credential?.exists ? (
              <DescList
                items={[
                  { label: "VPN 用户名", value: <Mono>{credential.username}</Mono> },
                  { label: "认证模式", value: credential.mode === "password" ? "用户名密码" : credential.mode },
                  { label: "凭据状态", value: credential.enabled ? "已启用" : "已禁用" },
                  { label: "必须重置", value: credential.must_reset ? "是（首次使用前需重置）" : "否" },
                  { label: "锁定状态", value: credential.locked ? "已锁定" + (credential.locked_until ? "（至 " + fmtDateTime(credential.locked_until, true) + "）" : "") : "未锁定" },
                  { label: "失败次数", value: String(credential.failed_attempts) },
                  { label: "最近认证成功", value: credential.last_success_at ? fmtDateTime(credential.last_success_at, true) : "—" },
                ]}
              />
            ) : (
              <p className="text-sm text-ink-2">该设备尚未创建 VPN 凭据。签发证书后会自动创建，或联系管理员处理。</p>
            )}
            {oneTimePassword && (
              <Banner tone="warn" title="一次性密码（仅本次显示，不会再次展示）">
                <div className="space-y-1">
                  <p>用户名：<Mono>{oneTimePassword.username}</Mono></p>
                  <p>密码：<Mono>{oneTimePassword.password}</Mono></p>
                  <p className="text-xs text-ink-3">请立即保存并转告用户；刷新或关闭后无法再次查看。</p>
                </div>
              </Banner>
            )}
            <div className="flex flex-wrap gap-2">
              <Button size="sm" loading={credBusy} onClick={() => void doResetVpnPassword(detail)}>
                {credential?.must_reset ? "生成初始密码" : "重置密码"}
              </Button>
              {credential?.exists && (
                <Button size="sm" loading={credBusy} onClick={() => void doToggleVpnCredential(detail, !credential.enabled)}>
                  {credential.enabled ? "禁用密码认证" : "启用密码认证"}
                </Button>
              )}
              {credential?.exists && credential.locked && (
                <Button size="sm" loading={credBusy} onClick={() => void doUnlockVpnCredential(detail)}>
                  解锁
                </Button>
              )}
            </div>
          </div>          <div className="mt-6 flex flex-wrap gap-2 border-t border-line pt-4">
            <Button icon={<Download size={14} />} disabled={!detail.configReady} onClick={() => void doDownload(detail)}>
              下载配置
            </Button>
            <Button icon={<Settings2 size={14} />} onClick={() => setPolicyOpen(detail)}>
              调整策略
            </Button>
            {detail.certificateId && canRenew(detail) && (
              <Button icon={<RotateCw size={14} />} disabled={busy} onClick={() => setConfirmCertAction({ asset: detail, action: "renew" })}>
                续期
              </Button>
            )}
            {detail.certificateId && canRotate(detail) && (
              <Button icon={<KeyRound size={14} />} disabled={busy} onClick={() => setConfirmCertAction({ asset: detail, action: "rotate" })}>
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
          </div>
        </Drawer>
      )}
      {policyOpen && (
        <PolicyAdjust
          deviceId={policyOpen.id}
          deviceName={policyOpen.name}
          current={policyData?.active}
          onClose={() => {
            setPolicyOpen(undefined);
            void refresh();
          }}
        />
      )}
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
          impact: ["禁用配置下载，吊销证书并核验 CRL。", "关联会话将被断开。", "固定 IP 占用关系仍保留在设备记录中。"],
          interruption: "该设备将立即失去访问权限。",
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
                  "吊销当前证书并签发全新 CN 的新证书。",
                  "旧证书与旧配置立即失效，需重新下载 .ovpn。",
                  "设备将使用新的证书身份，固定 IP 等分配关系保留在设备记录中。",
                ],
                interruption: "轮换完成前该设备无法使用旧证书连接。",
                confirmLabel: "提交轮换任务",
              }
            : {
                title: "续期证书",
                target: confirmCertAction ? confirmCertAction.asset.name + " · " + (confirmCertAction.asset.certCN ?? "") : "",
                impact: [
                  "为同一 CN 重新签发证书，有效期重置为 1 年。",
                  "证书序列号会更新，需重新下载 .ovpn 并替换客户端证书。",
                  "设备 CN 与归属关系保持不变。",
                ],
                confirmLabel: "提交续期任务",
              }
        }
        onCancel={() => setConfirmCertAction(undefined)}
        onConfirm={() => confirmCertAction && void doCertAction(confirmCertAction.asset, confirmCertAction.action)}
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
