import { Link, useRouter } from "../../lib/router";
import { useSession } from "../../state/session";
import { Bytes } from "../../ds/status";

import { unavailable } from "../portalApi";
import Contact from "../Contact";
import { useEffect, useState } from "react";
import { Check, Copy, Download, Laptop, Monitor, Pencil, Plus, RefreshCcw, Smartphone } from "lucide-react";
import { Button, Card, CardHeader, DescList, Mono, PageHeader } from "../../ds/primitives";
import { Tag, certStatusMeta } from "../../ds/status";
import { EmptyState, ErrorState, LoadingBlock, Banner } from "../../ds/feedback";

import { daysUntil, fmtDate, fmtDateTime, fmtRelative } from "../../lib/format";

import { MAX_DEVICES } from "../portalApi";
import { usePortal, type PortalDevice, type PortalRequest } from "../store";
import { DownloadDialog, NewDeviceDialog, ReissueDialog, RenameDialog, ResetVpnPasswordDialog, RevealPasswordDialog } from "../DeviceDialogs";
import { myDeviceVpnCredential } from "../../api/portal";
import type { ApiVpnCredential } from "../../api/types";

export function PlatformIcon({ p, className = "size-5" }: { p: string; className?: string }) {
  if (p === "iOS" || p === "Android") return <Smartphone className={className} />;
  if (p === "Linux") return <Monitor className={className} />;
  return <Laptop className={className} />;
}

export function CertTag({ d }: { d: PortalDevice }) {
  if (d.failed) return <Tag tone="bad">核验失败</Tag>;
  if (d.unissued) return <Tag>未签发</Tag>;
  const m = certStatusMeta[d.certStatus];
  return (
    <Tag tone={m.tone} icon={m.icon}>
      {m.label}
    </Tag>
  );
}

export function expiryText(d: PortalDevice) {
  if (d.certStatus === "revoked") return "已吊销，不可使用";
  if (!d.notAfter) return "尚未签发";
  const n = daysUntil(d.notAfter);
  if (n < 0) return `已于 ${fmtDate(d.notAfter)} 过期`;
  return `${fmtDate(d.notAfter)} 到期（剩余 ${n} 天）`;
}

export function credentialStatusText(credential: ApiVpnCredential | null) {
  if (!credential?.exists) return "未配置";
  if (credential.locked) return "已锁定";
  switch (credential.password_status) {
    case "uninitialized":
      return "未初始化";
    case "changed":
      return "已修改";
    case "initial":
      return "初始密码未修改";
    default:
      return "未初始化";
  }
}

export default function Devices({ id }: { id: string }) {
  const { navigate, path } = useRouter();
  const progress = path === "/portal/devices?requests";
  const { session } = useSession();
  const {
    devices: apiDevices,
    requests: apiRequests,
    oneTimeCredentials,
    sessions,
    stale,
    error,
    refresh,
    revealRequestPassword,
  } = usePortal();
  const devices: PortalDevice[] = apiDevices;
  const requests = apiRequests;
  const [dismissedCredentials, setDismissedCredentials] = useState<string[]>([]);
  const [copiedField, setCopiedField] = useState<string>();
  const visibleCredentials = oneTimeCredentials.filter((c) => !dismissedCredentials.includes(c.requestId));
  const copyCredential = async (field: string, value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedField(field);
      window.setTimeout(() => setCopiedField((cur) => (cur === field ? undefined : cur)), 1500);
    } catch {
      /* 剪贴板不可用时忽略 */
    }
  };
  const [rename, setRename] = useState<PortalDevice | null>(null);
  const [download, setDownload] = useState<PortalDevice | null>(null);
  const [reissue, setReissue] = useState<PortalDevice | null>(null);
  const [newOpen, setNewOpen] = useState(false);
  const [credential, setCredential] = useState<ApiVpnCredential | null>(null);
  const [passwordDevice, setPasswordDevice] = useState<PortalDevice | null>(null);
  const [revealRequest, setRevealRequest] = useState<PortalRequest | null>(null);
  const active = devices.filter((d) => d.certStatus !== "revoked");
  const pendingNew = requests.filter((r) => r.kind === "new_device" && r.status === "pending").length;
  const full = active.length + pendingNew >= MAX_DEVICES;

  useEffect(() => {
    if (!id) return;
    let cancelled = false;
    myDeviceVpnCredential(id)
      .then((result) => {
        if (!cancelled) setCredential(result.credential);
      })
      .catch(() => {
        if (!cancelled) setCredential(null);
      });
    return () => {
      cancelled = true;
    };
  }, [id, devices]);

  if (id) {
    const d = devices.find((x) => x.id === id);
    const history = sessions.filter((c) => c.deviceId === id);
    if (!d) {
      return (
        <Card>
          <EmptyState
            title="暂无设备记录"
            action={
              <Link to="/portal/devices" className="text-brand">
                返回我的设备
              </Link>
            }
          />
        </Card>
      );
    }
    const reason = session ? unavailable(session, d) : "";
    return (
      <>
        <Link className="inline-block py-3 text-sm text-brand" to="/portal/devices">
          返回我的设备
        </Link>
        <PageHeader title={d.name} desc={d.platform + " · " + (d.fixedIp || "未配置固定 IP")} />
        <Card className="mb-4 p-5">
          <DescList
            items={[
              { label: "证书状态", value: <CertTag d={d} /> },
              { label: "有效期", value: fmtDate(d.notBefore) + " 至 " + (d.notAfter ? fmtDate(d.notAfter) : "—") },
              { label: "下行合计", value: <Bytes value={history.reduce((n, c) => n + c.bytesIn, 0)} /> },
              { label: "上行合计", value: <Bytes value={history.reduce((n, c) => n + c.bytesOut, 0)} /> },
            ]}
          />
          {credential?.exists && (
            <div className="mt-4 rounded-md border border-line bg-subtle px-3 py-2.5">
              <div className="flex items-center justify-between">
                <p className="text-sm font-medium">VPN 认证（用户名密码）</p>
                <Tag tone={credential.locked || credential.password_status === "uninitialized" ? "bad" : credential.password_status === "changed" ? "warn" : "ok"}>
                  {credentialStatusText(credential)}
                </Tag>
              </div>
              <p className="mt-1.5 text-xs text-ink-2">
                VPN 用户名：<Mono className="text-ink-2">{credential.username}</Mono>
                {credential.last_success_at && <> · 最近认证成功 {fmtDateTime(credential.last_success_at)}</>}
              </p>
              {credential.password_changed_at && (
                <p className="mt-1 text-xs text-ink-3">密码状态更新于 {fmtDateTime(credential.password_changed_at)}</p>
              )}
              <p className="mt-1 text-xs text-ink-3">下载的配置不包含密码；连接时由客户端提示输入用户名密码。</p>
              <div className="mt-3 flex flex-wrap gap-2">
                <Button
                  size="sm"
                  icon={<Pencil size={14} />}
                  disabled={credential.locked || credential.password_status === "uninitialized"}
                  onClick={() => setPasswordDevice(d)}
                >
                  修改 VPN 密码
                </Button>
              </div>
              {credential.password_status === "uninitialized" && (
                <p className="mt-2 text-xs text-warn">凭据未初始化，请联系管理员设置密码后再连接。</p>
              )}
            </div>
          )}
          {reason && (
            <Banner tone="warn" className="mt-4">
              {reason} · <Contact />
            </Banner>
          )}
          <div className="mt-4 flex flex-wrap gap-2">
            <Button
              className="min-h-11 flex-auto"
              variant="primary"
              disabled={!!reason}
              onClick={() => setDownload(d)}
              icon={<Download size={16} />}
            >
              下载配置
            </Button>
            {d.certStatus !== "revoked" && (
              <>
                <Button className="min-h-11 flex-auto" icon={<Pencil size={16} />} onClick={() => setRename(d)}>
                  改名
                </Button>
                {!d.unissued &&
                  (requests.some((r) => r.deviceId === d.id && r.status === "pending") ? (
                    <Button className="min-h-11 flex-auto" onClick={() => navigate("/portal/devices?requests")}>
                      查看重签进度
                    </Button>
                  ) : (
                    <Button className="min-h-11 flex-auto" onClick={() => setReissue(d)}>
                      申请重签
                    </Button>
                  ))}
              </>
            )}
            <Button className="min-h-11 flex-auto" disabled={full} onClick={() => setNewOpen(true)}>
              申请新增设备
            </Button>
          </div>
          {full && <p className="mt-2 text-xs text-ink-2">设备名额已满（含预占），不能新增设备。</p>}
          <Link className="mt-3 inline-block text-sm text-brand" to="/portal/devices?requests">
            查看申请进度
          </Link>
        </Card>
        <Card>
          <CardHeader title="本机连接历史" desc="北京时间 · 仅统计该设备" />
          {!history.length && <EmptyState compact title="暂无连接" />}
          {history.map((c) => (
            <div key={c.id} className="flex flex-wrap justify-between gap-2 border-t border-line p-4 text-sm">
              <div>
                {fmtDateTime(c.startedAt)} 至 {c.endedAt ? fmtDateTime(c.endedAt) + (c.inferred ? "（推断）" : "") : stale ? "未知" : "在线"}
                <p className="text-xs text-ink-3">
                  来源 {c.sourceAddr} · VPN {c.vpn}
                </p>
              </div>
              <div>
                ↓ <Bytes value={c.bytesIn} /> · ↑ <Bytes value={c.bytesOut} />
              </div>
            </div>
          ))}
        </Card>
        <DownloadDialog device={download} onClose={() => setDownload(null)} />
        <RenameDialog device={rename} onClose={() => setRename(null)} />
        <NewDeviceDialog open={newOpen} onClose={() => setNewOpen(false)} />
        <ReissueDialog device={reissue} onClose={() => setReissue(null)} />
        <ResetVpnPasswordDialog device={passwordDevice} onClose={() => setPasswordDevice(null)} />
        <RevealPasswordDialog request={revealRequest} onClose={() => setRevealRequest(null)} />
      </>
    );
  }

  return (
    <>
      <PageHeader
        title="我的设备"
        desc="每台设备对应一张独立的 VPN 客户端证书。设备名称可修改，证书 CN 与序列号由系统分配。"
        actions={
          <Button variant="primary" icon={<Plus className="size-3.5" />} className="min-h-11" disabled={full || stale} onClick={() => setNewOpen(true)}>
            申请新增设备
          </Button>
        }
      />

      {error && !stale ? (
        <Card>
          <ErrorState onRetry={() => void refresh()} />
        </Card>
      ) : stale ? (
        <Card>
          <LoadingBlock rows={6} />
        </Card>
      ) : (
        <>
          <div className="mb-4 flex gap-2">
            <Button className="min-h-10" variant={progress ? "secondary" : "primary"} onClick={() => navigate("/portal/devices")}>
              设备列表
            </Button>
            <Button className="min-h-10" variant={progress ? "primary" : "secondary"} onClick={() => navigate("/portal/devices?requests")}>
              我的申请{pendingNew ? `（${pendingNew} 待审核）` : ""}
            </Button>
          </div>

          {!devices.length ? (
            <Card>
              <EmptyState
                title="暂无设备"
                desc="申请新增设备并等待管理员审核后，即可下载配置。"
                action={
                  <Button variant="primary" onClick={() => setNewOpen(true)}>
                    申请新增设备
                  </Button>
                }
              />
            </Card>
          ) : (
            <div className="grid gap-4 sm:grid-cols-2">
              {devices.map((d) => {
                const reason = session ? unavailable(session, d) : "";
                const pendingReissue = requests.some((r) => r.deviceId === d.id && r.status === "pending");
                return (
                  <Card key={d.id}>
                    <div className="flex items-start gap-3 p-4">
                      <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-brand-soft text-brand">
                        <PlatformIcon p={d.platform} />
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          <p className="truncate font-medium">{d.name}</p>
                          <CertTag d={d} />
                        </div>
                        <p className="mt-1 text-xs text-ink-3">
                          {d.platform} · {d.current_cn ? <Mono className="text-ink-2">{d.current_cn}</Mono> : "未签发"}
                        </p>
                        <p className="mt-1 text-xs text-ink-3">{expiryText(d)}</p>
                        <p className="mt-1 text-xs text-ink-3">
                          最近连接{" "}
                          {d.last_seen_at ? `${fmtDateTime(d.last_seen_at)}（${fmtRelative(d.last_seen_at)}）` : "从未连接"}
                        </p>
                        {reason && <div className="mt-2 text-xs text-warn">{reason} · <Contact /></div>}
                        {pendingReissue && (
                          <p className="mt-3 rounded-md bg-brand-soft px-2.5 py-1.5 text-xs text-brand">重签申请处理中</p>
                        )}
                      </div>
                      <Button className="shrink-0" onClick={() => navigate("/portal/devices/" + d.id)}>
                        设备详情
                      </Button>
                    </div>
                    {d.certStatus !== "revoked" && (
                      <div className="flex flex-wrap gap-2 border-t border-line px-4 py-3">
                        <Button size="sm" variant="primary" icon={<Download className="size-3.5" />} disabled={!!reason} className="min-h-11 flex-auto" onClick={() => setDownload(d)}>
                          下载配置
                        </Button>
                        <Button size="sm" className="min-h-11 flex-auto" icon={<Pencil className="size-3.5" />} onClick={() => setRename(d)}>
                          改名
                        </Button>
                        <Button
                          size="sm"
                          className="min-h-11 flex-auto"
                          icon={<RefreshCcw className="size-3.5" />}
                          disabled={d.unissued}
                          onClick={() => (pendingReissue ? navigate("/portal/devices?requests") : setReissue(d))}
                        >
                          {pendingReissue ? "查看重签进度" : "申请重签"}
                        </Button>
                      </div>
                    )}
                  </Card>
                );
              })}
            </div>
          )}

          {visibleCredentials.length > 0 && (
            <Card className="mt-5 border-warn-line">
              <CardHeader title="一次性 VPN 凭据" desc="请立即保存：关闭或刷新后无法再次查看。" />
              <ul className="divide-y divide-line">
                {visibleCredentials.map((c) => (
                  <li key={c.requestId} className="space-y-2 px-4 py-3">
                    <p className="text-sm text-ink">
                      {requests.find((r) => r.id === c.requestId)?.deviceName ?? "设备"} 的 VPN 认证凭据
                    </p>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-xs text-ink-3">用户名</span>
                      <Mono className="text-ink-2">{c.vpnUsername}</Mono>
                      <Button size="sm" icon={copiedField === c.requestId + "-user" ? <Check className="size-3.5" /> : <Copy className="size-3.5" />} onClick={() => void copyCredential(c.requestId + "-user", c.vpnUsername)}>
                        复制
                      </Button>
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-xs text-ink-3">密码</span>
                      <Mono className="text-ink-2">{c.vpnPassword}</Mono>
                      <Button size="sm" icon={copiedField === c.requestId + "-pass" ? <Check className="size-3.5" /> : <Copy className="size-3.5" />} onClick={() => void copyCredential(c.requestId + "-pass", c.vpnPassword)}>
                        复制
                      </Button>
                    </div>
                    <p className="text-xs text-warn">仅此一次显示，请立即保存。首次连接时请输入该用户名密码。</p>
                    <Button size="sm" variant="ghost" onClick={() => setDismissedCredentials((xs) => [...xs, c.requestId])}>
                      我已保存，关闭提示
                    </Button>
                  </li>
                ))}
              </ul>
            </Card>
          )}
          {progress && (
            <Card className="mt-5">
              <CardHeader title="我的申请" desc="新增设备与证书重签均需管理员审核。批准后自动签发；签发成功后可读取一次性 VPN 凭据。" />
              {requests.length === 0 ? (
                <EmptyState compact title="暂无申请" />
              ) : (
                <ul className="divide-y divide-line">
                  {requests.map((r) => (
                    <li key={r.id} className="flex flex-wrap items-center justify-between gap-2 px-4 py-3">
                      <div className="min-w-0 break-all">
                        <p className="text-sm text-ink">
                          {r.kind === "new_device" ? "新增设备" : "证书重签"} · {r.deviceName}
                        </p>
                        <p className="text-xs text-ink-3">
                          {r.reason} · 提交于 {fmtDateTime(r.createdAt)}
                        </p>
                        <p className="mt-1 text-xs text-ink-2">
                          有效期 {r.validityDays} 天 · 固定 IP {r.fixedIp || "动态"} · 密码{r.vpnCredentialMode === "manual" ? "手动设置" : "自动生成"}
                        </p>
                      </div>
                      <Tag tone={r.status === "pending" ? "brand" : r.status === "approved" ? "ok" : "warn"}>
                        {{ pending: "待审核", approved: "已批准", rejected: "已拒绝", revoked: "已撤销" }[r.status] || r.status}
                      </Tag>
                      <div className="w-full text-xs text-ink-2">
                        {r.platform} · {r.status === "pending" ? "等待管理员审核，未签发证书或分配 IP。" : r.status === "approved" ? "已批准，等待签发或已签发。" : "申请未通过。"}
                        {r.status === "approved" && r.credentialDeliveryReady && !r.passwordRevealedAt && !visibleCredentials.some((c) => c.requestId === r.id) && (
                          <Button size="sm" className="ml-2" disabled={!revealRequestPassword} onClick={() => setRevealRequest(r)}>
                            查看一次性密码
                          </Button>
                        )}
                        {r.status !== "pending" && <Contact />}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </Card>
          )}
        </>
      )}

      <RenameDialog device={rename} onClose={() => setRename(null)} />
      <DownloadDialog device={download} onClose={() => setDownload(null)} />
      <ReissueDialog device={reissue} onClose={() => setReissue(null)} />
      <NewDeviceDialog open={newOpen} onClose={() => setNewOpen(false)} />
      <ResetVpnPasswordDialog device={passwordDevice} onClose={() => setPasswordDevice(null)} />
      <RevealPasswordDialog request={revealRequest} onClose={() => setRevealRequest(null)} />
    </>
  );
}
