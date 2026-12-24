import { Link, useRouter } from "../../lib/router";
import { useSession } from "../../state/session";
import { Bytes } from "../../ds/status";

import { unavailable } from "../portalApi";
import Contact from "../Contact";
import { useEffect, useState } from "react";
import { Download, KeyRound, Laptop, Monitor, Pencil, Plus, RefreshCcw, Smartphone, Trash2 } from "lucide-react";
import { Button, Card, CardHeader, DescList, Mono, PageHeader } from "../../ds/primitives";
import { Tag, certStatusMeta } from "../../ds/status";
import { Banner, EmptyState, ErrorState, LoadingBlock } from "../../ds/feedback";
import { ConfirmDialog } from "../../ds/overlay";

import { daysUntil, fmtDate, fmtDateTime, fmtRelative } from "../../lib/format";

import { useSystemSettings } from "../../state/systemSettings";
import { usePortal, type PortalCertificateAsset, type PortalRequest } from "../store";
import { DownloadDialog, NewCertificateAssetDialog, OneTimeCredentialBanner, ReissueDialog, RenameDialog, ResetVpnPasswordDialog, RevealPasswordDialog } from "../CertificateAssetDialogs";
import { deleteMyCertificateAsset, myCertificateAssetTimeline, myCertificateVpnCredential } from "../../api/portal";
import type { ApiVpnCredential } from "../../api/types";
import { CertificateTimelineCard } from "../../components/CertificateTimeline";

export function PlatformIcon({ p, className = "size-5" }: { p: string; className?: string }) {
  if (p === "iOS" || p === "Android") return <Smartphone className={className} />;
  if (p === "Linux") return <Monitor className={className} />;
  return <Laptop className={className} />;
}

export function CertTag({ d }: { d: PortalCertificateAsset }) {
  const m = certStatusMeta[d.certStatus];
  return (
    <Tag tone={m.tone} icon={m.icon}>
      {m.label}
    </Tag>
  );
}

export function expiryText(d: PortalCertificateAsset) {
  if (d.certStatus === "revoked") return "已吊销 · 请重新申请";
  if (d.certStatus === "disabled") return "已停用 · 请重新申请";
  if (d.certStatus === "pending") return "待审批";
  if (d.certStatus === "issuing") return "签发中";
  if (d.certStatus === "unissued") return "尚未签发";
  if (d.certStatus === "failed") return "签发失败";
  if (d.certStatus === "rejected") return "证书申请已被拒绝，该记录不可使用";
  if (!d.notAfter) return "尚未签发";
  const n = daysUntil(d.notAfter);
  if (n < 0) return `已于 ${fmtDate(d.notAfter)} 过期`;
  return `${fmtDate(d.notAfter)} 到期（剩余 ${n} 天）`;
}

/** True when the certificate's certificate/config can no longer be used at all. */
export function certificateUnavailable(d: PortalCertificateAsset) {
  return ["revoked", "disabled", "failed", "rejected"].includes(d.certStatus);
}

/** True when the certificate was revoked by an administrator. A revoked
 * certificate keeps only two paths: delete it or request a reissue. Credential
 * reads, rename and password changes are closed; they return with the reissue. */
export function certificateRevoked(d: PortalCertificateAsset) {
  return d.certStatus === "revoked";
}

/** True when the certificate may request a reissue. A revoked or disabled
 * certificate (for example after an account restore) must be able to request
 * a fresh certificate as well. */
export function certificateReissuable(d: PortalCertificateAsset) {
  return ["valid", "expiring", "expired", "revoked", "disabled"].includes(d.certStatus);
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

export default function CertificateAssets({ id }: { id: string }) {
  const { navigate } = useRouter();
  const { session } = useSession();
  const settings = useSystemSettings();
  const {
    certificates: apiCertificateAssets,
    requests: apiRequests,
    oneTimeCredentials,
    sessions,
    stale,
    error,
    refresh,
  } = usePortal();
  const certificates: PortalCertificateAsset[] = apiCertificateAssets;
  const requests = apiRequests;
  const [rename, setRename] = useState<PortalCertificateAsset | null>(null);
  const [download, setDownload] = useState<PortalCertificateAsset | null>(null);
  const [reissue, setReissue] = useState<PortalCertificateAsset | null>(null);
  const [newOpen, setNewOpen] = useState(false);
  const [credential, setCredential] = useState<ApiVpnCredential | null>(null);
  const [passwordCertificateAsset, setPasswordCertificateAsset] = useState<PortalCertificateAsset | null>(null);
  const [revealRequest, setRevealRequest] = useState<PortalRequest | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<PortalCertificateAsset | null>(null);
  const [deleting, setDeleting] = useState(false);
  // Applications now create a real pending certificate immediately. Counting the
  // request separately would double-count that certificate against the quota.
  const active = certificates.filter((d) => !certificateUnavailable(d));
  const full = active.length >= settings.certificate_limit_per_user;
  const certificateDeletable = (d: PortalCertificateAsset) => ["pending", "rejected", "revoked"].includes(d.certStatus);
  const doDelete = async (certificate: PortalCertificateAsset) => {
    if (deleting) return;
    setDeleting(true);
    try {
      await deleteMyCertificateAsset(certificate.id);
      setDeleteTarget(null);
      await refresh();
      if (id === certificate.id) navigate("/portal/certificates");
    } finally {
      setDeleting(false);
    }
  };

  useEffect(() => {
    if (!id) return;
    let cancelled = false;
    myCertificateVpnCredential(id)
      .then((result) => {
        if (!cancelled) setCredential(result.credential);
      })
      .catch(() => {
        if (!cancelled) setCredential(null);
      });
    return () => {
      cancelled = true;
    };
  }, [id, certificates]);

  if (id) {
    const d = certificates.find((x) => x.id === id);
    const history = sessions.filter((c) => c.certificateId === id);
    if (!d) {
      return (
        <Card>
          <EmptyState
            title="暂无证书记录"
            action={
              <Link to="/portal/certificates" className="text-brand">
                返回我的证书
              </Link>
            }
          />
        </Card>
      );
    }
    const reason = session ? unavailable(session, d) : "";
    const revoked = certificateRevoked(d);
    // A revoked certificate's credential is dead: hide every credential entry
    // (banner, info block, password change). The reissue flow installs fresh ones.
    const detailSessionCredential = !revoked
      ? oneTimeCredentials.find((cr) => {
          const request = requests.find((r) => r.id === cr.requestId);
          return request?.certificateId === d.id && !cr.saved;
        })
      : undefined;
    const detailInitialCredential = !revoked
      ? requests.find(
          (r) => r.certificateId === d.id && r.status === "approved" && r.credentialDeliveryReady && !r.passwordRevealedAt,
        )
      : undefined;
    return (
      <>
        <Link className="inline-block py-3 text-sm text-brand" to="/portal/certificates">
          返回我的证书
        </Link>
        <PageHeader title={d.name} desc={d.platform + " · " + (d.fixedIp || "未配置固定 IP")} />
        {(detailSessionCredential || detailInitialCredential) && (
          <Banner
            tone="warn"
            className="mb-4"
            title="有一次性 VPN 凭据尚未保存"
            action={
              <Button
                size="sm"
                variant="primary"
                icon={<KeyRound className="size-3.5" />}
                onClick={() => {
                  const target = detailSessionCredential
                    ? requests.find((r) => r.id === detailSessionCredential.requestId)
                    : detailInitialCredential;
                  if (target) setRevealRequest(target);
                }}
              >
                {detailSessionCredential ? "查看一次性凭据" : "查看初始凭据"}
              </Button>
            }
          >
            请立即保存，关闭或刷新页面后无法再次查看。
          </Banner>
        )}
        <Card className="mb-4 p-5">
          <DescList
            items={[
              { label: "证书状态", value: <CertTag d={d} /> },
              { label: "到期时间", value: d.notAfter ? fmtDate(d.notAfter) : "—" },
              { label: "下行合计", value: <Bytes value={history.reduce((n, c) => n + c.bytesIn, 0)} /> },
              { label: "上行合计", value: <Bytes value={history.reduce((n, c) => n + c.bytesOut, 0)} /> },
            ]}
          />
          {credential?.exists && certificateReissuable(d) && !revoked && (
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
                  disabled={certificateUnavailable(d) || credential.locked || credential.password_status === "uninitialized"}
                  onClick={() => setPasswordCertificateAsset(d)}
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
            {certificateReissuable(d) && (
              <>
                {!revoked && (
                  <Button
                    className="min-h-11 flex-auto"
                    variant="primary"
                    disabled={!!reason || certificateUnavailable(d)}
                    onClick={() => setDownload(d)}
                    icon={<Download size={16} />}
                  >
                    下载配置
                  </Button>
                )}
                {!revoked && (
                  <Button className="min-h-11 flex-auto" icon={<Pencil size={16} />} disabled={certificateUnavailable(d)} onClick={() => setRename(d)}>
                    改名
                  </Button>
                )}
                {requests.some((r) => r.certificateId === d.id && (r.status === "pending" || r.displayState === "issuing")) ? (
                  <Button className="min-h-11 flex-auto" onClick={() => navigate("/portal/requests")}>
                    查看重签进度
                  </Button>
                ) : (
                  <Button className="min-h-11 flex-auto" onClick={() => setReissue(d)}>
                    申请重签
                  </Button>
                )}
              </>
            )}
            {certificateDeletable(d) && (
              <Button className="min-h-11 flex-auto" variant="danger-outline" icon={<Trash2 size={16} />} disabled={deleting} onClick={() => setDeleteTarget(d)}>
                删除证书
              </Button>
            )}
            <Button className="min-h-11 flex-auto" disabled={full} onClick={() => setNewOpen(true)}>
              申请新增证书
            </Button>
          </div>
          {full && <p className="mt-2 text-xs text-ink-2">证书名额已满（含预占），不能新增证书。</p>}
          <Link className="mt-3 inline-block text-sm text-brand" to="/portal/requests">
            查看申请进度
          </Link>
        </Card>
        <div className="mb-4">
          <CertificateTimelineCard load={(signal) => myCertificateAssetTimeline(id, signal)} />
        </div>
        <Card>
          <CardHeader title="本机连接历史" desc="北京时间 · 仅统计该证书" />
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
        <DownloadDialog certificate={download} onClose={() => setDownload(null)} />
        <RenameDialog certificate={rename} onClose={() => setRename(null)} />
        <NewCertificateAssetDialog open={newOpen} onClose={() => setNewOpen(false)} />
        <ReissueDialog certificate={reissue} onClose={() => setReissue(null)} />
        <ResetVpnPasswordDialog certificate={passwordCertificateAsset} onClose={() => setPasswordCertificateAsset(null)} />
        <RevealPasswordDialog request={revealRequest} onClose={() => setRevealRequest(null)} />
        <ConfirmDialog
          open={!!deleteTarget}
          spec={{
            title: "删除证书",
            target: deleteTarget?.name ?? "",
            impact: [
              "待审批、已拒绝或已吊销的证书可删除。已吊销证书的凭据已禁用，删除后记录从列表隐藏。",
              "证书记录将从列表隐藏，相关待审批申请会解除证书关联。",
              "审计与历史任务仍会保留，便于管理员追溯。",
            ],
            interruption: "删除任务提交后由后台执行，完成前请勿重复提交。",
            danger: true,
            confirmLabel: "确认删除",
          }}
          onCancel={() => setDeleteTarget(null)}
          onConfirm={() => deleteTarget && void doDelete(deleteTarget)}
          busy={deleting}
        />
      </>
    );
  }

  return (
    <>
      <PageHeader
        title="我的证书"
        desc="每台证书对应一张独立的 VPN 客户端证书。证书名称可修改，证书 CN 与序列号由系统分配。"
        actions={
          <Button variant="primary" icon={<Plus className="size-3.5" />} className="min-h-11" disabled={full || stale} onClick={() => setNewOpen(true)}>
            申请新增证书
          </Button>
        }
      />

      {(() => {
        const pending = oneTimeCredentials.find((cr) => {
          const request = requests.find((r) => r.id === cr.requestId);
          return !cr.saved && request;
        });
        if (!pending) return null;
        const request = requests.find((r) => r.id === pending.requestId);
        const certificate = certificates.find((d) => d.id === request?.certificateId);
        if (!certificate || certificateRevoked(certificate)) return null;
        return <OneTimeCredentialBanner certificate={certificate} onOpen={setRevealRequest} />;
      })()}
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
          {!certificates.length ? (
            <Card>
              <EmptyState
                title="暂无证书"
                desc="申请新增证书并等待管理员审核后，即可下载配置。"
                action={
                  <Button variant="primary" onClick={() => setNewOpen(true)}>
                    申请新增证书
                  </Button>
                }
              />
            </Card>
          ) : (
            <div className="grid gap-4 sm:grid-cols-2">
              {certificates.map((d) => {
                const reason = session ? unavailable(session, d) : "";
                const pendingReissue = requests.some(
                  (r) => r.certificateId === d.id && r.kind === "reissue" && (r.status === "pending" || r.displayState === "issuing"),
                );
                const pendingNewRequest = requests.some(
                  (r) => r.certificateId === d.id && r.kind === "new_certificate" && (r.status === "pending" || r.displayState === "issuing"),
                );
                const initialCredentialRequest = requests.find(
                  (r) => r.certificateId === d.id && r.status === "approved" && r.credentialDeliveryReady && !r.passwordRevealedAt,
                );
                const sessionCredential = oneTimeCredentials.find((cr) => {
                  const request = requests.find((r) => r.id === cr.requestId);
                  return request?.certificateId === d.id && !cr.saved;
                });
                return (
                  <Card key={d.id} className="flex h-full flex-col">
                    <div className="flex flex-1 items-start gap-3 p-4">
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
                        {(pendingReissue || pendingNewRequest) && (
                          <p className="mt-3 rounded-md bg-brand-soft px-2.5 py-1.5 text-xs text-brand">
                            申请处理中 · <Link to="/portal/requests" className="font-medium hover:underline">查看进度</Link>
                          </p>
                        )}
                      </div>
                      <Button className="shrink-0" onClick={() => navigate("/portal/certificates/" + d.id)}>
                        证书详情
                      </Button>
                    </div>
                    {(certificateReissuable(d) || certificateDeletable(d) || sessionCredential || initialCredentialRequest) && (
                      <div className="flex flex-wrap gap-2 border-t border-line px-4 py-3">
                        {certificateReissuable(d) && (
                          <>
                            {!certificateRevoked(d) && (
                              <Button size="sm" variant="primary" icon={<Download className="size-3.5" />} disabled={!!reason || certificateUnavailable(d)} className="min-h-11 flex-auto" onClick={() => setDownload(d)}>
                                下载配置
                              </Button>
                            )}
                            {!certificateRevoked(d) && (
                              <Button size="sm" className="min-h-11 flex-auto" icon={<Pencil className="size-3.5" />} disabled={certificateUnavailable(d)} onClick={() => setRename(d)}>
                                改名
                              </Button>
                            )}
                            <Button
                              size="sm"
                              className="min-h-11 flex-auto"
                              icon={<RefreshCcw className="size-3.5" />}
                              onClick={() => (pendingReissue ? navigate("/portal/requests") : setReissue(d))}
                            >
                              {pendingReissue ? "查看重签进度" : "申请重签"}
                            </Button>
                          </>
                        )}
                        {!certificateRevoked(d) && (sessionCredential || initialCredentialRequest) && (
                          <Button
                            size="sm"
                            className="min-h-11 flex-auto"
                            variant="primary"
                            icon={<KeyRound className="size-3.5" />}
                            onClick={() => {
                              const target = sessionCredential
                                ? requests.find((r) => r.id === sessionCredential.requestId)
                                : initialCredentialRequest;
                              if (target) setRevealRequest(target);
                            }}
                          >
                            {sessionCredential ? "查看一次性凭据" : "查看初始凭据"}
                          </Button>
                        )}
                        {certificateDeletable(d) && (
                          <Button size="sm" variant="danger-outline" className="min-h-11 flex-auto" icon={<Trash2 className="size-3.5" />} disabled={deleting} onClick={() => setDeleteTarget(d)}>
                            删除证书
                          </Button>
                        )}
                      </div>
                    )}
                  </Card>
                );
              })}
            </div>
          )}

        </>
      )}

      <RenameDialog certificate={rename} onClose={() => setRename(null)} />
      <DownloadDialog certificate={download} onClose={() => setDownload(null)} />
      <ReissueDialog certificate={reissue} onClose={() => setReissue(null)} />
      <NewCertificateAssetDialog open={newOpen} onClose={() => setNewOpen(false)} />
      <ResetVpnPasswordDialog certificate={passwordCertificateAsset} onClose={() => setPasswordCertificateAsset(null)} />
      <ConfirmDialog
        open={!!deleteTarget}
        spec={{
          title: "删除证书",
          target: deleteTarget?.name ?? "",
          impact: [
            "仅待审批或已拒绝的证书可删除。",
            "证书记录将从列表隐藏，相关待审批申请会解除证书关联。",
            "审计与历史任务仍会保留，便于管理员追溯。",
          ],
          interruption: "删除任务提交后由后台执行，完成前请勿重复提交。",
          danger: true,
          confirmLabel: "确认删除",
        }}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => deleteTarget && void doDelete(deleteTarget)}
        busy={deleting}
      />
      <RevealPasswordDialog request={revealRequest} onClose={() => setRevealRequest(null)} />
    </>
  );
}
