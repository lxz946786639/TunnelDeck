import { Link, useRouter } from "../../lib/router";
import { useSession } from "../../state/session";
import { Bytes, OnlineBadge } from "../../ds/status";

import { unavailable } from "../portalApi";
import Contact from "../Contact";
import { useEffect, useRef, useState } from "react";
import {
  ClipboardList,
  Download,
  KeyRound,
  Laptop,
  Monitor,
  Pencil,
  Plus,
  RefreshCcw,
  Smartphone,
  Trash2,
  Zap,
} from "lucide-react";
import { Button, Card, CardHeader, DescList, Mono, PageHeader } from "../../ds/primitives";
import { Tag, certStatusMeta } from "../../ds/status";
import { Banner, EmptyState, ErrorState, LoadingBlock } from "../../ds/feedback";
import { ConfirmDialog, Modal, useToast } from "../../ds/overlay";

import {
  fmtDate,
  fmtDateTime,
  fmtRelative,
  remainingValidity,
  requestFailureMessage,
} from "../../lib/format";

import { useSystemSettings } from "../../state/systemSettings";
import { usePortal, type PortalCertificateAsset, type PortalRequest } from "../store";
import {
  CertificateTypeChoiceDialog,
  DownloadDialog,
  NewCertificateAssetDialog,
  OneTimeCredentialBanner,
  ReissueDialog,
  RenameDialog,
  ResetVpnPasswordDialog,
  RevealPasswordDialog,
  TempCertificateCredentialDialog,
  type TempCredentialTarget,
} from "../CertificateAssetDialogs";
import { MyRequestsDialog } from "../RequestsDialogs";
import {
  deleteMyCertificateAsset,
  myCertificateAssetTimeline,
  myCertificateOperation,
  myCertificateVpnCredential,
  renewMyCertificateAsset,
} from "../../api/portal";
import type { ApiOperation, ApiVpnCredential } from "../../api/types";
import { CertificateTimelineCard } from "../../components/CertificateTimeline";

const TEMP_MIGRATION_REASON_PREFIX = "临时证书命名规则迁移";
const TEMP_MIGRATION_NOTICE = "临时证书已按新命名规则重建，请重新下载配置并查看新凭据。";

const RENEW_POLL_INTERVAL_MS = 1000;
const RENEW_POLL_MAX_ATTEMPTS = 30;
const RENEW_TERMINAL_STATES = new Set([
  "succeeded",
  "failed",
  "rolled_back",
  "partially_failed",
  "manual_recovery_required",
  "cancelled",
]);

/** 等待指定时间；组件卸载时通过 signal 立即结束等待。 */
function waitForRenewPoll(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve) => {
    if (signal.aborted) {
      resolve();
      return;
    }
    let timer: ReturnType<typeof setTimeout>;
    const onAbort = () => {
      clearTimeout(timer);
      resolve();
    };
    timer = setTimeout(() => {
      signal.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    signal.addEventListener("abort", onAbort, { once: true });
  });
}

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
  if (d.certStatus === "failed") {
    return d.certificate_type === "temp"
      ? "签发失败，可删除后重新申请"
      : "签发失败，可申请重签或删除";
  }
  if (d.certStatus === "rejected") return "证书申请已被拒绝，该记录不可使用";
  if (!d.notAfter) return "尚未签发";
  const remaining = remainingValidity(d.notAfter);
  if (!remaining) return "尚未签发";
  if (remaining.expired) return `已于 ${fmtDate(d.notAfter)} 过期`;
  return `${fmtDate(d.notAfter)} 到期（${remaining.text}）`;
}

/** Complementary text for the card expiry line: the status tag already
 * carries the status word, so only the extra hint is rendered next to it. */
function expiryLineText(d: PortalCertificateAsset): string {
  switch (d.certStatus) {
    case "revoked":
    case "disabled":
      return "请重新申请";
    case "pending":
    case "issuing":
    case "unissued":
      return "";
    case "failed":
      return d.certificate_type === "temp" ? "可删除后重新申请" : "可申请重签或删除";
    case "rejected":
      return "该记录不可使用";
    default:
      return expiryText(d);
  }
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

/** True when the certificate may request a reissue or be handled by the
 * standard certificate actions. A revoked, disabled or failed normal
 * certificate must be able to request a fresh certificate as well; temp
 * certificates never expose reissue in the UI. */
export function certificateReissuable(d: PortalCertificateAsset) {
  return ["valid", "expiring", "expired", "revoked", "disabled", "failed"].includes(d.certStatus);
}

/** True when the certificate can currently be used for a VPN connection, so
 * downloading its configuration makes sense. Mirrors the backend
 * downloadableCertificateAsset gate: only valid/expiring certificates whose
 * config is ready are downloadable; expired or revoked ones must renew or
 * reissue first. */
export function certificateDownloadable(d: PortalCertificateAsset) {
  return ["valid", "expiring"].includes(d.certStatus);
}

/** True when the owner may remove the certificate. Failed issuances never
 * produced a usable certificate and can be deleted to free the quota. */
export function certificateDeletable(d: PortalCertificateAsset) {
  return ["pending", "rejected", "revoked", "failed"].includes(d.certStatus);
}

/** True when the owner can view the repeatable credential of a temporary certificate. */
export function tempCredentialViewable(d: PortalCertificateAsset) {
  return (
    d.certificate_type === "temp" &&
    !certificateRevoked(d) &&
    !["failed", "pending", "rejected", "disabled"].includes(d.certStatus)
  );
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
  const toast = useToast();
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
  const [typeChoiceOpen, setTypeChoiceOpen] = useState(false);
  const [renewing, setRenewing] = useState<string | null>(null);
  const [renewTarget, setRenewTarget] = useState<PortalCertificateAsset | null>(null);
  const renewAbortRef = useRef<AbortController | null>(null);
  const [credential, setCredential] = useState<ApiVpnCredential | null>(null);
  const [passwordCertificateAsset, setPasswordCertificateAsset] =
    useState<PortalCertificateAsset | null>(null);
  const [revealRequest, setRevealRequest] = useState<PortalRequest | null>(null);
  const [tempCredentialTarget, setTempCredentialTarget] = useState<TempCredentialTarget | null>(
    null,
  );
  const [deleteTarget, setDeleteTarget] = useState<PortalCertificateAsset | null>(null);
  const [deleting, setDeleting] = useState(false);
  /** 「我的申请」弹窗：null 为关闭；certificateId 存在时只显示该证书相关的申请。 */
  const [requestsDialog, setRequestsDialog] = useState<{ certificateId?: string } | null>(null);
  const openRequestsDialog = (certificateId?: string) => setRequestsDialog({ certificateId });
  // Applications now create a real pending certificate immediately. Counting the
  // request separately would double-count that certificate against the quota.
  // Normal and temporary quotas are independent.
  const normalUsed = certificates.filter(
    (d) => d.certificate_type === "normal" && !certificateUnavailable(d),
  ).length;
  const tempUsed =
    certificates.filter(
      (d) =>
        d.certificate_type === "temp" &&
        !["revoked", "disabled", "failed", "rejected"].includes(d.certStatus),
    ).length +
    requests.filter(
      (r) =>
        r.certificateType === "temp" &&
        ["pending", "approved", "issuing"].includes(r.displayState) &&
        !r.credentialDeliveryReady,
    ).length;
  const isTemp = (d: PortalCertificateAsset) => d.certificate_type === "temp";
  const canRenewTemp = (d: PortalCertificateAsset) =>
    isTemp(d) && d.certStatus === "expired" && !!d.certificate?.id;
  const renewHours = settings.temp_cert_validity_hours ?? 24;

  const doRenew = async (d: PortalCertificateAsset) => {
    if (renewAbortRef.current) return;
    const controller = new AbortController();
    renewAbortRef.current = controller;
    setRenewTarget(null);
    setRenewing(d.id);
    try {
      const { operation_id } = await renewMyCertificateAsset(d.id);
      let outcome: ApiOperation | undefined;
      for (let attempt = 0; attempt <= RENEW_POLL_MAX_ATTEMPTS; attempt++) {
        if (attempt > 0) await waitForRenewPoll(RENEW_POLL_INTERVAL_MS, controller.signal);
        if (controller.signal.aborted) return;
        try {
          const { operation } = await myCertificateOperation(operation_id, controller.signal);
          if (RENEW_TERMINAL_STATES.has(operation.state)) {
            outcome = operation;
            break;
          }
        } catch {
          if (controller.signal.aborted) return;
        }
      }
      // The renewal endpoint is asynchronous. Refresh the portal store once
      // the task reaches a terminal state so the certificate list/details
      // switch to the new validity without a manual page refresh.
      await Promise.resolve(refresh()).catch(() => undefined);
      if (controller.signal.aborted) return;
      if (outcome?.state === "succeeded") {
        // Renewal re-issues the certificate, but the previously downloaded
        // .ovpn profile still embeds the expired cert and is rejected on
        // reconnect. Open the download dialog right away so the user gets the
        // fresh profile instead of reconnecting with a dead one.
        setDownload(d);
        toast({
          tone: "ok",
          title: "临时证书续期成功",
          desc: `新证书已签发（有效期 ${renewHours} 小时）。旧配置已失效，请在弹窗中重新下载配置后再连接。`,
        });
      } else if (outcome) {
        toast({
          tone: "bad",
          title: "临时证书续期未成功",
          desc: "请稍后重试或联系管理员，也可在证书详情的时间线查看处理记录。",
        });
      } else {
        toast({
          tone: "warn",
          title: "续期任务处理中",
          desc: "证书状态尚未更新，页面会定时自动刷新。",
        });
      }
    } catch (cause) {
      if (controller.signal.aborted) return;
      await Promise.resolve(refresh()).catch(() => undefined);
      toast({ tone: "bad", title: "续期失败", desc: requestFailureMessage(cause, "") });
    } finally {
      if (renewAbortRef.current === controller) renewAbortRef.current = null;
      if (!controller.signal.aborted) setRenewing(null);
    }
  };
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

  useEffect(
    () => () => {
      renewAbortRef.current?.abort();
    },
    [],
  );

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

  const renewDialog = (
    <Modal
      open={!!renewTarget}
      onClose={() => {
        if (!renewing) setRenewTarget(null);
      }}
      title={`确认续期 ${renewHours} 小时？`}
      desc="请确认续期信息；提交后由后台重新签发证书。续期成功后旧配置立即失效，需重新下载配置才能连接。"
      width={480}
      footer={
        <>
          <Button disabled={!!renewing} onClick={() => setRenewTarget(null)}>
            取消
          </Button>
          <Button variant="primary" onClick={() => renewTarget && void doRenew(renewTarget)}>
            确认续期
          </Button>
        </>
      }
    >
      {renewTarget && (
        <div className="space-y-4">
          <div className="rounded-md border border-line bg-subtle px-3 py-2.5">
            <p className="font-medium text-ink">{renewTarget.name}</p>
            <p className="mt-1 break-all font-mono text-xs text-ink-3">
              {renewTarget.current_cn || "—"}
            </p>
          </div>
          <div className="space-y-1.5 text-sm text-ink-2">
            <p>
              续期有效期：<span className="font-medium text-ink">{renewHours} 小时</span>
              （当前后台配置）
            </p>
            <p>新到期时间：从当前时间起顺延 {renewHours} 小时</p>
            <p>证书名称、CN、路由策略与 VPN 密码保持不变。</p>
          </div>
          <Banner tone="neutral">
            提交后将创建后台续期任务；完成后本页会自动更新证书状态，无需手动刷新。
          </Banner>
        </div>
      )}
    </Modal>
  );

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
    const failed = d.certStatus === "failed";
    const migrationNotice = requests.some(
      (r) =>
        r.certificateId === d.id &&
        r.kind === "quick_temp" &&
        (r.reason ?? "").startsWith(TEMP_MIGRATION_REASON_PREFIX) &&
        !r.passwordRevealedAt,
    );
    const detailRemaining = d.notAfter ? remainingValidity(d.notAfter) : null;
    const reissueInProgress = requests.some(
      (r) => r.certificateId === d.id && (r.status === "pending" || r.displayState === "issuing"),
    );
    // A revoked certificate's credential is dead: hide every credential entry
    // (banner, info block, password change). The reissue flow installs fresh ones.
    const detailSessionCredential =
      !revoked && !isTemp(d)
        ? oneTimeCredentials.find((cr) => {
            const request = requests.find((r) => r.id === cr.requestId);
            return request?.certificateId === d.id && !cr.saved;
          })
        : undefined;
    const detailInitialCredential =
      !revoked && !isTemp(d)
        ? requests.find(
            (r) =>
              r.certificateId === d.id &&
              r.status === "approved" &&
              r.credentialDeliveryReady &&
              !r.passwordRevealedAt,
          )
        : undefined;
    const tempViewable = tempCredentialViewable(d);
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
          {migrationNotice && (
            <Banner tone="warn" className="mb-4" title="临时证书已重建">
              {TEMP_MIGRATION_NOTICE}
            </Banner>
          )}
          <DescList
            items={[
              {
                label: "证书状态",
                value: (
                  <div className="flex flex-wrap items-center gap-2">
                    <CertTag d={d} />
                    <Tag noIcon tone={isTemp(d) ? "warn" : "ok"}>
                      {isTemp(d) ? "临时" : "普通"}
                    </Tag>
                  </div>
                ),
              },
              {
                label: "到期时间",
                value: d.notAfter
                  ? `${fmtDate(d.notAfter)}${detailRemaining ? `（${detailRemaining.text}）` : ""}`
                  : "—",
              },
              {
                label: "下行合计",
                value: <Bytes value={history.reduce((n, c) => n + c.bytesIn, 0)} />,
              },
              {
                label: "上行合计",
                value: <Bytes value={history.reduce((n, c) => n + c.bytesOut, 0)} />,
              },
            ]}
          />
          {credential?.exists && certificateReissuable(d) && !revoked && !failed && !isTemp(d) && (
            <div className="mt-4 rounded-md border border-line bg-subtle px-3 py-2.5">
              <div className="flex items-center justify-between">
                <p className="text-sm font-medium">VPN 认证（用户名密码）</p>
                <Tag
                  tone={
                    credential.locked || credential.password_status === "uninitialized"
                      ? "bad"
                      : credential.password_status === "changed"
                        ? "warn"
                        : "ok"
                  }
                >
                  {credentialStatusText(credential)}
                </Tag>
              </div>
              <p className="mt-1.5 text-xs text-ink-2">
                VPN 用户名：<Mono className="text-ink-2">{credential.username}</Mono>
                {credential.last_success_at && (
                  <> · 最近认证成功 {fmtDateTime(credential.last_success_at)}</>
                )}
              </p>
              {credential.password_changed_at && (
                <p className="mt-1 text-xs text-ink-3">
                  密码状态更新于 {fmtDateTime(credential.password_changed_at)}
                </p>
              )}
              <p className="mt-1 text-xs text-ink-3">
                下载的配置不包含密码；连接时由客户端提示输入用户名密码。
              </p>
              <div className="mt-3 flex flex-wrap gap-2">
                <Button
                  size="sm"
                  icon={<Pencil size={14} />}
                  disabled={
                    certificateUnavailable(d) ||
                    credential.locked ||
                    credential.password_status === "uninitialized"
                  }
                  onClick={() => setPasswordCertificateAsset(d)}
                >
                  修改 VPN 密码
                </Button>
              </div>
              {credential.password_status === "uninitialized" && (
                <p className="mt-2 text-xs text-warn">
                  凭据未初始化，请联系管理员设置密码后再连接。
                </p>
              )}
            </div>
          )}
          {isTemp(d) && !revoked && credential?.exists && (
            <div className="mt-4 rounded-md border border-line bg-subtle px-3 py-2.5">
              <div className="flex items-center justify-between">
                <p className="text-sm font-medium">VPN 认证（用户名密码）</p>
                <Tag tone="ok">自动生成 · 不可修改</Tag>
              </div>
              <p className="mt-1.5 text-xs text-ink-2">
                VPN 用户名：<Mono className="text-ink-2">{credential.username}</Mono>
              </p>
              <p className="mt-1 text-xs text-ink-3">
                临时证书密码由系统自动生成且不可修改，可随时返回本页再次查看。
              </p>
            </div>
          )}
          {reason && (
            <Banner tone="warn" className="mt-4">
              {reason} · <Contact />
            </Banner>
          )}
          <div className="mt-4 flex flex-wrap gap-2">
            {!failed && certificateReissuable(d) && (
              <>
                {certificateDownloadable(d) && (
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
                {!isTemp(d) && (
                  <>
                    {!revoked && (
                      <Button
                        className="min-h-11 flex-auto"
                        icon={<Pencil size={16} />}
                        disabled={certificateUnavailable(d)}
                        onClick={() => setRename(d)}
                      >
                        改名
                      </Button>
                    )}
                    {reissueInProgress ? (
                      <Button
                        className="min-h-11 flex-auto"
                        onClick={() => openRequestsDialog(d.id)}
                      >
                        查看重签进度
                      </Button>
                    ) : (
                      <Button className="min-h-11 flex-auto" onClick={() => setReissue(d)}>
                        申请重签
                      </Button>
                    )}
                  </>
                )}
              </>
            )}
            {failed && !isTemp(d) && (
              <Button
                className="min-h-11 flex-auto"
                icon={<RefreshCcw size={16} />}
                onClick={() => (reissueInProgress ? openRequestsDialog(d.id) : setReissue(d))}
              >
                {reissueInProgress ? "查看重签进度" : "申请重签"}
              </Button>
            )}
            {canRenewTemp(d) && (
              <Button
                className="min-h-11 flex-auto"
                icon={<RefreshCcw size={16} />}
                loading={renewing === d.id}
                onClick={() => setRenewTarget(d)}
              >
                续期
              </Button>
            )}
            {tempViewable && (
              <Button
                className="min-h-11 flex-auto"
                icon={<KeyRound size={16} />}
                onClick={() =>
                  setTempCredentialTarget({ certificateId: d.id, certificateName: d.name })
                }
              >
                查看凭据
              </Button>
            )}
            {certificateDeletable(d) && (
              <Button
                className="min-h-11 flex-auto"
                variant="danger-outline"
                icon={<Trash2 size={16} />}
                disabled={deleting}
                onClick={() => setDeleteTarget(d)}
              >
                删除证书
              </Button>
            )}
            <Button
              className="min-h-11 flex-auto"
              disabled={stale}
              onClick={() => setTypeChoiceOpen(true)}
            >
              申请新增证书
            </Button>
          </div>
          <Button
            className="mt-3"
            icon={<ClipboardList size={16} />}
            onClick={() => openRequestsDialog(d.id)}
          >
            查看申请进度
          </Button>
        </Card>
        <div className="mb-4">
          <CertificateTimelineCard load={(signal) => myCertificateAssetTimeline(id, signal)} />
        </div>
        <Card>
          <CardHeader title="本机连接历史" desc="北京时间 · 仅统计该证书" />
          {!history.length && <EmptyState compact title="暂无连接" />}
          {history.map((c) => (
            <div
              key={c.id}
              className="flex flex-wrap justify-between gap-2 border-t border-line p-4 text-sm"
            >
              <div>
                {fmtDateTime(c.startedAt)} 至{" "}
                {c.endedAt ? (
                  fmtDateTime(c.endedAt) + (c.inferred ? "（推断）" : "")
                ) : stale ? (
                  "未知"
                ) : (
                  <OnlineBadge />
                )}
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
        <CertificateTypeChoiceDialog
          open={typeChoiceOpen}
          onClose={() => setTypeChoiceOpen(false)}
          onChooseNormal={() => setNewOpen(true)}
          onQuickIssued={(request) => {
            if (!request.certificateId) {
              toast({
                tone: "ok",
                title: "临时证书申请已提交",
                desc: "请稍后在「我的证书」中查看凭据。",
              });
              return;
            }
            toast({
              tone: "ok",
              title: "临时证书免审批申请已提交",
              desc: "系统正在自动签发，凭据就绪后将在此显示。",
            });
            setTempCredentialTarget({
              certificateId: request.certificateId,
              certificateName: request.certificateName,
            });
          }}
          settings={{
            ...settings,
            temp_cert_enabled: !!settings.temp_cert_enabled,
            temp_cert_allowed_routes: settings.temp_cert_allowed_routes ?? [],
            temp_cert_validity_hours: settings.temp_cert_validity_hours ?? 24,
            temp_cert_limit_per_user: settings.temp_cert_limit_per_user ?? 1,
          }}
          normalUsed={normalUsed}
          tempUsed={tempUsed}
        />
        <DownloadDialog certificate={download} onClose={() => setDownload(null)} />
        <RenameDialog certificate={rename} onClose={() => setRename(null)} />
        <NewCertificateAssetDialog open={newOpen} onClose={() => setNewOpen(false)} />
        <ReissueDialog certificate={reissue} onClose={() => setReissue(null)} />
        <ResetVpnPasswordDialog
          certificate={passwordCertificateAsset}
          onClose={() => setPasswordCertificateAsset(null)}
        />
        <RevealPasswordDialog request={revealRequest} onClose={() => setRevealRequest(null)} />
        <TempCertificateCredentialDialog
          target={tempCredentialTarget}
          onClose={() => setTempCredentialTarget(null)}
        />
        {renewDialog}
        <MyRequestsDialog
          open={!!requestsDialog}
          certificateId={requestsDialog?.certificateId}
          onClose={() => setRequestsDialog(null)}
        />
        <ConfirmDialog
          open={!!deleteTarget}
          spec={{
            title: "删除证书",
            target: deleteTarget?.name ?? "",
            impact: [
              "待审批、已拒绝、已吊销或签发失败的证书可删除。已吊销证书的凭据已禁用，删除后记录从列表隐藏。",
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
          <div className="flex flex-wrap items-center gap-2">
            <Button
              icon={<ClipboardList className="size-3.5" />}
              className="min-h-11"
              onClick={() => openRequestsDialog()}
            >
              我的申请
            </Button>
            <Button
              variant="primary"
              icon={<Plus className="size-3.5" />}
              className="min-h-11"
              disabled={stale}
              onClick={() => setTypeChoiceOpen(true)}
            >
              申请新增证书
            </Button>
          </div>
        }
      />

      <Banner
        tone="neutral"
        className="mb-4"
        action={
          <Link to="/portal/security" className="text-sm font-medium text-brand hover:underline">
            查看安全须知
          </Link>
        }
      >
        请妥善保管证书，请勿外借，一机一用；证书泄漏或遗失，请及时重签或联系管理员吊销处理。
      </Banner>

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
                  <Button
                    variant="primary"
                    disabled={stale}
                    onClick={() => setTypeChoiceOpen(true)}
                  >
                    申请新增证书
                  </Button>
                }
              />
            </Card>
          ) : (
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              {certificates.map((d) => {
                const reason = session ? unavailable(session, d) : "";
                const failed = d.certStatus === "failed";
                const tempViewable = tempCredentialViewable(d);
                const migrationNotice = requests.some(
                  (r) =>
                    r.certificateId === d.id &&
                    r.kind === "quick_temp" &&
                    (r.reason ?? "").startsWith(TEMP_MIGRATION_REASON_PREFIX) &&
                    !r.passwordRevealedAt,
                );
                const pendingReissue = requests.some(
                  (r) =>
                    r.certificateId === d.id &&
                    r.kind === "reissue" &&
                    (r.status === "pending" || r.displayState === "issuing"),
                );
                const pendingNewRequest = requests.some(
                  (r) =>
                    r.certificateId === d.id &&
                    r.kind === "new_certificate" &&
                    (r.status === "pending" || r.displayState === "issuing"),
                );
                const initialCredentialRequest = !isTemp(d)
                  ? requests.find(
                      (r) =>
                        r.certificateId === d.id &&
                        r.status === "approved" &&
                        r.credentialDeliveryReady &&
                        !r.passwordRevealedAt,
                    )
                  : undefined;
                const sessionCredential = !isTemp(d)
                  ? oneTimeCredentials.find((cr) => {
                      const request = requests.find((r) => r.id === cr.requestId);
                      return request?.certificateId === d.id && !cr.saved;
                    })
                  : undefined;
                const expiryLine = expiryLineText(d);
                return (
                  <Card key={d.id} className="flex h-full flex-col">
                    <div className="flex flex-1 items-start gap-3 p-4">
                      <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-brand-soft text-brand">
                        <PlatformIcon p={d.platform} />
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-2">
                          <Tag noIcon tone={isTemp(d) ? "warn" : "ok"}>
                            {isTemp(d) ? "临时" : "普通"}
                          </Tag>
                          <p className="truncate font-medium">{d.name}</p>
                        </div>
                        <p className="mt-1 text-xs text-ink-3">
                          {d.platform} ·{" "}
                          {d.current_cn ? (
                            <Mono className="text-ink-2">{d.current_cn}</Mono>
                          ) : (
                            "未签发"
                          )}
                        </p>
                        <p className="mt-1 flex items-center gap-2 text-xs text-ink-3">
                          <CertTag d={d} />
                          {expiryLine && <span className="truncate">{expiryLine}</span>}
                        </p>
                        <p className="mt-1 text-xs text-ink-3">
                          最近连接{" "}
                          {d.last_seen_at
                            ? `${fmtDateTime(d.last_seen_at)}（${fmtRelative(d.last_seen_at)}）`
                            : "从未连接"}
                        </p>
                        {reason && (
                          <div className="mt-2 text-xs text-warn">
                            {reason} · <Contact />
                          </div>
                        )}
                        {migrationNotice && (
                          <Banner tone="warn" className="mt-3">
                            {TEMP_MIGRATION_NOTICE}
                          </Banner>
                        )}
                        {(pendingReissue || pendingNewRequest) && (
                          <p className="mt-3 rounded-md bg-brand-soft px-2.5 py-1.5 text-xs text-brand">
                            申请处理中 ·{" "}
                            <button
                              type="button"
                              className="font-medium hover:underline"
                              onClick={() => openRequestsDialog(d.id)}
                            >
                              查看进度
                            </button>
                          </p>
                        )}
                      </div>
                      <Button
                        className="shrink-0"
                        onClick={() => navigate("/portal/certificates/" + d.id)}
                      >
                        证书详情
                      </Button>
                    </div>
                    {(certificateReissuable(d) ||
                      certificateDeletable(d) ||
                      sessionCredential ||
                      initialCredentialRequest ||
                      tempViewable) && (
                      <div className="flex flex-wrap gap-2 border-t border-line px-4 py-3">
                        {!failed && certificateReissuable(d) && (
                          <>
                            {certificateDownloadable(d) && (
                              <Button
                                size="sm"
                                variant="primary"
                                icon={<Download className="size-3.5" />}
                                disabled={!!reason || certificateUnavailable(d)}
                                className="min-h-11 flex-auto"
                                onClick={() => setDownload(d)}
                              >
                                下载配置
                              </Button>
                            )}
                            {!isTemp(d) && (
                              <>
                                {!certificateRevoked(d) && (
                                  <Button
                                    size="sm"
                                    className="min-h-11 flex-auto"
                                    icon={<Pencil className="size-3.5" />}
                                    disabled={certificateUnavailable(d)}
                                    onClick={() => setRename(d)}
                                  >
                                    改名
                                  </Button>
                                )}
                                <Button
                                  size="sm"
                                  className="min-h-11 flex-auto"
                                  icon={<RefreshCcw className="size-3.5" />}
                                  onClick={() =>
                                    pendingReissue ? openRequestsDialog(d.id) : setReissue(d)
                                  }
                                >
                                  {pendingReissue ? "查看重签进度" : "申请重签"}
                                </Button>
                              </>
                            )}
                          </>
                        )}
                        {failed && !isTemp(d) && (
                          <Button
                            size="sm"
                            className="min-h-11 flex-auto"
                            icon={<RefreshCcw className="size-3.5" />}
                            onClick={() =>
                              pendingReissue ? openRequestsDialog(d.id) : setReissue(d)
                            }
                          >
                            {pendingReissue ? "查看重签进度" : "申请重签"}
                          </Button>
                        )}
                        {canRenewTemp(d) && (
                          <Button
                            size="sm"
                            className="min-h-11 flex-auto"
                            icon={<Zap className="size-3.5" />}
                            loading={renewing === d.id}
                            onClick={() => setRenewTarget(d)}
                          >
                            续期
                          </Button>
                        )}
                        {tempViewable && (
                          <Button
                            size="sm"
                            className="min-h-11 flex-auto"
                            variant="primary"
                            icon={<KeyRound className="size-3.5" />}
                            onClick={() =>
                              setTempCredentialTarget({
                                certificateId: d.id,
                                certificateName: d.name,
                              })
                            }
                          >
                            查看凭据
                          </Button>
                        )}
                        {!certificateRevoked(d) &&
                          (sessionCredential || initialCredentialRequest) && (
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
                          <Button
                            size="sm"
                            variant="danger-outline"
                            className="min-h-11 flex-auto"
                            icon={<Trash2 className="size-3.5" />}
                            disabled={deleting}
                            onClick={() => setDeleteTarget(d)}
                          >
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

      <CertificateTypeChoiceDialog
        open={typeChoiceOpen}
        onClose={() => setTypeChoiceOpen(false)}
        onChooseNormal={() => setNewOpen(true)}
        onQuickIssued={(request) => {
          if (!request.certificateId) {
            toast({
              tone: "ok",
              title: "临时证书申请已提交",
              desc: "请稍后在「我的证书」中查看凭据。",
            });
            return;
          }
          toast({
            tone: "ok",
            title: "临时证书免审批申请已提交",
            desc: "系统正在自动签发，凭据就绪后将在此显示。",
          });
          setTempCredentialTarget({
            certificateId: request.certificateId,
            certificateName: request.certificateName,
          });
        }}
        settings={{
          ...settings,
          temp_cert_enabled: !!settings.temp_cert_enabled,
          temp_cert_allowed_routes: settings.temp_cert_allowed_routes ?? [],
          temp_cert_validity_hours: settings.temp_cert_validity_hours ?? 24,
          temp_cert_limit_per_user: settings.temp_cert_limit_per_user ?? 1,
        }}
        normalUsed={normalUsed}
        tempUsed={tempUsed}
      />
      <RenameDialog certificate={rename} onClose={() => setRename(null)} />
      <DownloadDialog certificate={download} onClose={() => setDownload(null)} />
      <ReissueDialog certificate={reissue} onClose={() => setReissue(null)} />
      <NewCertificateAssetDialog open={newOpen} onClose={() => setNewOpen(false)} />
      <ResetVpnPasswordDialog
        certificate={passwordCertificateAsset}
        onClose={() => setPasswordCertificateAsset(null)}
      />
      <ConfirmDialog
        open={!!deleteTarget}
        spec={{
          title: "删除证书",
          target: deleteTarget?.name ?? "",
          impact: [
            "待审批、已拒绝、已吊销或签发失败的证书可删除。",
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
      <TempCertificateCredentialDialog
        target={tempCredentialTarget}
        onClose={() => setTempCredentialTarget(null)}
      />
      {renewDialog}
      <MyRequestsDialog
        open={!!requestsDialog}
        certificateId={requestsDialog?.certificateId}
        onClose={() => setRequestsDialog(null)}
      />
    </>
  );
}
