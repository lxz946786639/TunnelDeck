import { useRouter } from "../lib/router";
import Contact from "./Contact";
import { useState, useEffect } from "react";
import { useSystemSettings } from "../state/systemSettings";
import { Check, Copy, Download, KeyRound, Plus, ShieldCheck, Trash2, Zap } from "lucide-react";
import { Button, Checkbox, DescList, Field, Input, Mono, Select, Textarea } from "../ds/primitives";
import { Tag } from "../ds/status";
import { Modal, useToast } from "../ds/overlay";
import { Banner } from "../ds/feedback";
import { fmtDate, requestFailureMessage } from "../lib/format";
import { usePortal, type PortalRequest } from "./store";
import type { ApiPortalSystemSettings } from "../api/portal";
import type { PortalCertificateAsset } from "./store";
import { routeErrors } from "../state/policy";
import { ApiClientError } from "../api/client";
import {
  downloadMyCertificateAssetProfile,
  getPoolAvailable,
  myCertificateInitialPassword,
} from "../api/portal";
import FixedIpSelect from "../components/FixedIpSelect";

export function RenameDialog({
  certificate,
  onClose,
}: {
  certificate: PortalCertificateAsset | null;
  onClose: () => void;
}) {
  const { renameCertificateAsset, certificates } = usePortal();
  const toast = useToast();
  const [name, setName] = useState("");
  const [deviceDescription, setDeviceDescription] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (certificate) {
      setName(certificate.name);
      setDeviceDescription(certificate.device_description || "");
      setErr(null);
    }
  }, [certificate]);
  const save = async () => {
    const v = name.trim();
    if (v.length < 2 || v.length > 20) return setErr("证书名称需为 2–20 个字符");
    if (certificates.some((d) => d.id !== certificate!.id && d.name === v))
      return setErr("与本人其他证书名称重复");
    setBusy(true);
    try {
      await renameCertificateAsset(certificate!.id, v, deviceDescription.trim());
      onClose();
      toast({
        tone: "ok",
        title: "证书资料已保存",
        desc: "证书身份和接入权限不受影响；设备说明仅为备注。",
      });
    } catch (cause) {
      setErr(requestFailureMessage(cause, "保存失败"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={!!certificate}
      onClose={onClose}
      title="修改证书资料"
      desc="设备说明仅为用途备注，不限制证书可在哪台设备上使用。"
      width={500}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" loading={busy} onClick={save}>
            保存
          </Button>
        </>
      }
    >
      {certificate && (
        <div className="space-y-4">
          <Field label="证书名称" required error={err} hint="2–20 个字符">
            <Input
              value={name}
              invalid={!!err}
              onChange={(e) => setName(e.target.value)}
              autoComplete="off"
            />
          </Field>
          {certificate.current_cn && (
            <p className="text-xs text-ink-3">
              证书 CN：<Mono className="text-ink-2">{certificate.current_cn}</Mono>（不可修改）
            </p>
          )}
          <Field label="设备说明（可选）" hint="仅用于资产备注，不限制证书在哪台设备上使用。">
            <Input
              value={deviceDescription}
              maxLength={120}
              onChange={(e) => setDeviceDescription(e.target.value)}
              placeholder="例如：办公笔记本"
            />
          </Field>
        </div>
      )}
    </Modal>
  );
}

export function DownloadDialog({
  certificate,
  onClose,
}: {
  certificate: PortalCertificateAsset | null;
  onClose: () => void;
}) {
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    setError("");
  }, [certificate]);
  const download = async () => {
    if (!certificate || busy) return;
    setBusy(true);
    setError("");
    try {
      const blob = await downloadMyCertificateAssetProfile(certificate.id);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = certificate.name.replace(/[^\w.-]/g, "_") + ".ovpn";
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      onClose();
      toast({
        tone: "ok",
        title: "配置已开始下载",
        desc: "请妥善保管，一机一用；如泄漏请及时重签或联系管理员。",
      });
    } catch (cause) {
      setError(requestFailureMessage(cause, "下载失败"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={!!certificate}
      onClose={onClose}
      title="下载证书配置"
      width={480}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button
            variant="primary"
            icon={<Download className="size-3.5" />}
            loading={busy}
            onClick={download}
          >
            下载 .ovpn
          </Button>
        </>
      }
    >
      {certificate && (
        <div className="space-y-4">
          <Banner tone="neutral">
            配置文件包含本证书的客户端证书与私钥，仅限本人使用。下载会记录审计，不会在页面回显内容。连接时需要输入
            VPN
            用户名密码（由管理员生成，不会写入配置文件）。请妥善保管、一机一用，不要外借或转发给他人；如泄漏或遗失，请及时重签或联系管理员。
          </Banner>
          {error && (
            <Banner tone="bad" title="下载失败">
              {error} · <Contact />
            </Banner>
          )}
          <DescList
            cols={1}
            items={[
              { label: "证书", value: certificate.name },
              { label: "平台", value: certificate.platform },
              { label: "创建时间", value: fmtDate(certificate.created_at) },
            ]}
          />
        </div>
      )}
    </Modal>
  );
}

type RequestConfigState = {
  validityDays: number;
  vpnMode: "auto" | "manual";
  vpnPassword: string;
  confirmPassword: string;
  fixedIp: string;
  requestedRoutes: string[];
};

function requestConfigFrom(validityDays = 365): RequestConfigState {
  return {
    validityDays,
    vpnMode: "auto",
    vpnPassword: "",
    confirmPassword: "",
    fixedIp: "",
    requestedRoutes: [],
  };
}

function validateRequestConfig(
  config: RequestConfigState,
  allowedRoutes: string[],
  passwordMinLength: number,
) {
  if (
    !Number.isInteger(config.validityDays) ||
    config.validityDays < 1 ||
    config.validityDays > 3650
  )
    return "有效期需为 1–3650 天";
  if (config.vpnMode === "manual") {
    if (config.vpnPassword.length < passwordMinLength)
      return `手动密码至少 ${passwordMinLength} 位`;
    if (config.vpnPassword !== config.confirmPassword) return "两次输入的密码不一致";
  }
  if (
    config.fixedIp.trim() &&
    !/^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/.test(config.fixedIp.trim())
  )
    return "固定 IP 格式无效";
  const requestedRouteErrors = routeErrors(config.requestedRoutes, allowedRoutes).filter(Boolean);
  if (requestedRouteErrors.length) return "申请访问网段：" + requestedRouteErrors[0];
  return "";
}

function RequestConfigFields({
  config,
  setConfig,
  allowedRoutes,
  passwordMinLength,
  showRouteEditor = true,
  currentFixedIp = "",
}: {
  config: RequestConfigState;
  setConfig: (next: RequestConfigState) => void;
  allowedRoutes: string[];
  passwordMinLength: number;
  showRouteEditor?: boolean;
  /** 重签等场景下证书当前占用的固定 IP：不在可选列表时也保留为选项。 */
  currentFixedIp?: string;
}) {
  return (
    <div className="space-y-4">
      <div className="space-y-3 rounded-md border border-line bg-subtle px-3 py-3">
        <p className="text-xs font-medium text-ink-3">证书与 VPN 密码</p>
        <Field label="申请有效期（天）" required hint="范围 1–3650 天">
          <Input
            type="number"
            min={1}
            max={3650}
            value={config.validityDays}
            onChange={(e) => setConfig({ ...config, validityDays: Number(e.target.value) })}
          />
        </Field>
        <Field label="VPN 密码方式">
          <Select
            value={config.vpnMode}
            onChange={(e) => setConfig({ ...config, vpnMode: e.target.value as "auto" | "manual" })}
          >
            <option value="auto">自动生成</option>
            <option value="manual">手动设置</option>
          </Select>
        </Field>
        {config.vpnMode === "manual" && (
          <>
            <Field
              label="手动密码"
              required
              hint={`至少 ${passwordMinLength} 位；管理员审批时不可查看或修改`}
            >
              <Input
                type="password"
                value={config.vpnPassword}
                onChange={(e) => setConfig({ ...config, vpnPassword: e.target.value })}
                autoComplete="new-password"
              />
            </Field>
            <Field label="确认密码" required>
              <Input
                type="password"
                value={config.confirmPassword}
                onChange={(e) => setConfig({ ...config, confirmPassword: e.target.value })}
                autoComplete="new-password"
              />
            </Field>
          </>
        )}
        <Field
          label="固定 VPN IP（可选）"
          hint="留空由地址池动态分配；仅可选择地址池内当前未被占用的 IP"
        >
          <FixedIpSelect
            value={config.fixedIp}
            onChange={(next) => setConfig({ ...config, fixedIp: next })}
            loadAvailable={getPoolAvailable}
            currentIp={currentFixedIp}
          />
        </Field>
      </div>
      {showRouteEditor && (
        <div className="space-y-2 rounded-md border border-line bg-subtle px-3 py-3">
          <p className="text-sm font-medium">访问网段（业务需求）</p>
          <p className="text-xs text-ink-3">
            填写需要访问的业务网段；路由策略由管理员审批时统一配置。
          </p>
          <Field
            label="访问网段（IPv4 CIDR，每行一个）"
            hint="固定 VPN IP 是隧道地址，不参与访问网段判断"
          >
            <div className="space-y-2">
              {config.requestedRoutes.map((route, index) => (
                <div key={index} className="flex gap-2">
                  <Input
                    value={route}
                    onChange={(e) => {
                      const next = [...config.requestedRoutes];
                      next[index] = e.target.value;
                      setConfig({ ...config, requestedRoutes: next });
                    }}
                    placeholder="例如 192.168.1.0/24"
                  />
                  <Button
                    icon={<Trash2 className="size-3.5" />}
                    onClick={() =>
                      setConfig({
                        ...config,
                        requestedRoutes: config.requestedRoutes.filter((_, i) => i !== index),
                      })
                    }
                  />
                </div>
              ))}
              <Button
                icon={<Plus className="size-3.5" />}
                onClick={() =>
                  setConfig({ ...config, requestedRoutes: [...config.requestedRoutes, ""] })
                }
              >
                添加网段
              </Button>
            </div>
          </Field>
        </div>
      )}
    </div>
  );
}

export function ResetVpnPasswordDialog({
  certificate,
  onClose,
}: {
  certificate: PortalCertificateAsset | null;
  onClose: () => void;
}) {
  const toast = useToast();
  const { changeCertificateAssetVpnPassword } = usePortal();
  const settings = useSystemSettings();
  const [current, setCurrent] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (certificate) {
      setCurrent("");
      setPassword("");
      setConfirm("");
      setError("");
    }
  }, [certificate]);
  const save = async () => {
    if (!certificate) return;
    if (password.length < settings.password_min_length)
      return setError(`新密码至少 ${settings.password_min_length} 位`);
    if (password !== confirm) return setError("两次输入的新密码不一致");
    setBusy(true);
    setError("");
    try {
      await changeCertificateAssetVpnPassword(certificate.id, current, password, confirm);
      onClose();
      toast({ tone: "ok", title: "VPN 密码已修改", desc: "下次连接请使用新密码。" });
    } catch (cause) {
      setError(requestFailureMessage(cause, "修改失败"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={!!certificate}
      onClose={onClose}
      title={"修改 VPN 密码 · " + (certificate?.name ?? "")}
      desc="需要输入当前证书 VPN 密码。"
      width={440}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" loading={busy} onClick={() => void save()}>
            保存
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {error && <Banner tone="warn">{error}</Banner>}
        <Field label="当前密码" required>
          <Input
            type="password"
            value={current}
            onChange={(e) => setCurrent(e.target.value)}
            autoComplete="current-password"
          />
        </Field>
        <Field label="新密码" required>
          <Input
            type="password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            autoComplete="new-password"
          />
        </Field>
        <Field label="确认新密码" required>
          <Input
            type="password"
            value={confirm}
            onChange={(e) => setConfirm(e.target.value)}
            autoComplete="new-password"
          />
        </Field>
      </div>
    </Modal>
  );
}

/**
 * 普通证书的一次性 VPN 凭据弹窗（两阶段）：
 * 阶段一「确认读取」说明一次性语义；点击读取后切换到阶段二「凭据展示」，
 * 用户名/密码分行展示并各自提供复制按钮。凭据仅保留在本会话内存中，
 * 用户确认保存后（markCredentialSaved）顶部提示条消失。
 */
export function RevealPasswordDialog({
  open = true,
  request,
  onClose,
}: {
  open?: boolean;
  request: PortalRequest | null;
  onClose: () => void;
}) {
  const { revealRequestPassword, oneTimeCredentials, markCredentialSaved } = usePortal();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const [phase, setPhase] = useState<"confirm" | "show">("confirm");
  const [copiedField, setCopiedField] = useState<string>();
  const credential = request
    ? oneTimeCredentials.find((c) => c.requestId === request.id)
    : undefined;
  useEffect(() => {
    setBusy(false);
    setCopiedField(undefined);
    setPhase(credential ? "show" : "confirm");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [request]);
  const showCredential = phase === "show" && !!credential;
  const copy = async (field: string, value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedField(field);
      window.setTimeout(() => setCopiedField((cur) => (cur === field ? undefined : cur)), 1500);
    } catch {
      toast({ tone: "bad", title: "复制失败", desc: "浏览器未允许访问剪贴板，请手动选择并复制。" });
    }
  };
  const reveal = async () => {
    if (!request || busy) return;
    setBusy(true);
    try {
      await revealRequestPassword(request.id);
      setPhase("show");
    } catch (cause) {
      toast({ tone: "bad", title: "读取失败", desc: requestFailureMessage(cause, "") });
    } finally {
      setBusy(false);
    }
  };
  // Any dismissal after the credential was shown counts as acknowledged:
  // the one-time password is gone server-side, so the portal must stop
  // nagging about an unsaved credential the user can no longer retrieve.
  const dismiss = () => {
    if (request && phase === "show") markCredentialSaved(request.id);
    onClose();
  };
  // Temporary certificates never use the one-time flow; they have their own
  // repeatable credential dialog below. Guard here so a stale caller can never
  // surface one-time copy for a temporary certificate.
  const normalRequest = request && request.certificateType !== "temp" ? request : null;
  return (
    <Modal
      open={open && !!normalRequest}
      onClose={dismiss}
      title={showCredential ? "一次性 VPN 凭据" : "查看一次性 VPN 凭据"}
      desc={
        showCredential ? "请立即保存：关闭或刷新后无法再次查看。" : "凭据仅可读取一次，请立即保存。"
      }
      width={480}
      footer={
        showCredential ? (
          <>
            <Button onClick={dismiss}>关闭</Button>
            <Button variant="primary" onClick={dismiss}>
              我已保存，关闭
            </Button>
          </>
        ) : (
          <Button onClick={onClose}>取消</Button>
        )
      }
    >
      {normalRequest && !showCredential && (
        <div className="space-y-4">
          <Banner tone="warn">
            读取后凭据仅在本次会话中显示一次，关闭或刷新页面后无法再次查看。首次连接 VPN
            时请输入该用户名和密码；忘记密码可在证书详情页修改。
          </Banner>
          <Button variant="primary" loading={busy} disabled={busy} onClick={() => void reveal()}>
            读取并显示凭据
          </Button>
        </div>
      )}
      {showCredential && credential && (
        <div className="space-y-4">
          <Banner tone="warn">仅此一次显示，请立即保存。首次连接时请输入该用户名密码。</Banner>
          <div className="space-y-3 rounded-md border border-line bg-subtle px-4 py-3">
            <p className="text-sm font-medium text-ink">
              {normalRequest?.certificateName || credential.vpnUsername || "证书"} 的 VPN 认证凭据
            </p>
            <div className="flex flex-wrap items-center gap-2">
              <span className="w-12 shrink-0 text-xs text-ink-3">用户名</span>
              <Mono className="min-w-0 flex-1 break-all text-ink-2">{credential.vpnUsername}</Mono>
              <Button
                size="sm"
                icon={
                  copiedField === "user" ? (
                    <Check className="size-3.5" />
                  ) : (
                    <Copy className="size-3.5" />
                  )
                }
                onClick={() => void copy("user", credential.vpnUsername)}
              >
                复制
              </Button>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <span className="w-12 shrink-0 text-xs text-ink-3">密码</span>
              <Mono className="min-w-0 flex-1 break-all text-ink-2">{credential.vpnPassword}</Mono>
              <Button
                size="sm"
                icon={
                  copiedField === "pass" ? (
                    <Check className="size-3.5" />
                  ) : (
                    <Copy className="size-3.5" />
                  )
                }
                onClick={() => void copy("pass", credential.vpnPassword)}
              >
                复制
              </Button>
            </div>
          </div>
        </div>
      )}
    </Modal>
  );
}

export type TempCredentialTarget = { certificateId: string; certificateName?: string };

/**
 * 临时证书凭据弹窗：临时证书密码自动生成且不可修改，因此可以反复查看。
 * 刚申请完成、签发尚未结束时自动轮询，凭据就绪后直接展示。
 */
export function TempCertificateCredentialDialog({
  target,
  onClose,
}: {
  target: TempCredentialTarget | null;
  onClose: () => void;
}) {
  const toast = useToast();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [credential, setCredential] = useState<{ username: string; password: string } | null>(null);
  const [copiedField, setCopiedField] = useState<string>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    setPending(false);
    setError("");
    setCredential(null);
    setCopiedField(undefined);
    if (!target) return;
    let cancelled = false;
    let timer: number | undefined;
    const load = async () => {
      try {
        const result = await myCertificateInitialPassword(target.certificateId);
        if (cancelled) return;
        setCredential({ username: result.vpn_username, password: result.password });
        setPending(false);
        setError("");
      } catch (cause) {
        if (cancelled) return;
        const code = cause instanceof ApiClientError ? cause.code : "";
        if (code === "INITIAL_PASSWORD_UNAVAILABLE") {
          setPending(true);
          setError("");
          timer = window.setTimeout(() => void load(), 2000);
          return;
        }
        setPending(false);
        setError(requestFailureMessage(cause, "临时证书凭据读取失败"));
      }
    };
    void load();
    return () => {
      cancelled = true;
      if (timer) window.clearTimeout(timer);
    };
  }, [target?.certificateId, attempt]);
  const copy = async (field: string, value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedField(field);
      window.setTimeout(() => setCopiedField((cur) => (cur === field ? undefined : cur)), 1500);
    } catch {
      toast({ tone: "bad", title: "复制失败", desc: "浏览器未允许访问剪贴板，请手动选择并复制。" });
    }
  };
  return (
    <Modal
      open={!!target}
      onClose={onClose}
      title={credential ? "临时证书凭据" : "查看临时证书凭据"}
      desc="临时证书密码由系统自动生成且不可修改，可随时再次查看。"
      width={480}
      footer={<Button onClick={onClose}>关闭</Button>}
    >
      {target && (
        <div className="space-y-4">
          {pending && (
            <Banner tone="warn" title="临时证书签发 / 密码投递中，请稍候">
              系统正在自动签发临时证书并生成 VPN 密码，页面将自动刷新；凭据就绪后将在此显示。
            </Banner>
          )}
          {error && (
            <div className="space-y-3">
              <Banner tone="warn" title="凭据读取失败">
                {error}
              </Banner>
              <Button onClick={() => setAttempt((n) => n + 1)}>重新读取</Button>
            </div>
          )}
          {!credential && !pending && !error && (
            <p className="text-sm text-ink-2">正在读取临时证书凭据…</p>
          )}
          {credential && (
            <>
              <Banner tone="warn">
                临时证书密码不可修改，可随时返回本页再次查看；请妥善保管，不要转发给他人。
              </Banner>
              <div className="space-y-3 rounded-md border border-line bg-subtle px-4 py-3">
                <p className="text-sm font-medium text-ink">
                  {target.certificateName
                    ? `${target.certificateName} 的 VPN 认证凭据`
                    : "VPN 认证凭据"}
                </p>
                <div className="flex flex-wrap items-center gap-2">
                  <span className="w-12 shrink-0 text-xs text-ink-3">用户名</span>
                  <Mono className="min-w-0 flex-1 break-all text-ink-2">{credential.username}</Mono>
                  <Button
                    size="sm"
                    icon={
                      copiedField === "user" ? (
                        <Check className="size-3.5" />
                      ) : (
                        <Copy className="size-3.5" />
                      )
                    }
                    onClick={() => void copy("user", credential.username)}
                  >
                    复制
                  </Button>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <span className="w-12 shrink-0 text-xs text-ink-3">密码</span>
                  <Mono className="min-w-0 flex-1 break-all text-ink-2">{credential.password}</Mono>
                  <Button
                    size="sm"
                    icon={
                      copiedField === "pass" ? (
                        <Check className="size-3.5" />
                      ) : (
                        <Copy className="size-3.5" />
                      )
                    }
                    onClick={() => void copy("pass", credential.password)}
                  >
                    复制
                  </Button>
                </div>
              </div>
            </>
          )}
        </div>
      )}
    </Modal>
  );
}

/**
 * 证书列表/详情页顶部的凭据提示条：存在尚未确认保存的本会话凭据时显示，
 * 点击重新打开凭据弹窗，避免误关导致密码丢失。
 */
export function OneTimeCredentialBanner({
  certificate,
  onOpen,
}: {
  certificate: PortalCertificateAsset;
  onOpen: (request: PortalRequest) => void;
}) {
  const { requests, oneTimeCredentials } = usePortal();
  const pending = oneTimeCredentials.filter((c) => {
    const request = requests.find((r) => r.id === c.requestId);
    return !c.saved && request?.certificateId === certificate.id;
  });
  if (!pending.length) return null;
  const first = pending[0];
  const request = requests.find((r) => r.id === first.requestId);
  return (
    <Banner
      tone="warn"
      className="mb-4"
      title="有一次性 VPN 凭据尚未保存"
      action={
        <Button
          size="sm"
          variant="primary"
          icon={<KeyRound className="size-3.5" />}
          onClick={() =>
            onOpen(
              request ??
                ({ id: first.requestId, certificateName: certificate.name } as PortalRequest),
            )
          }
        >
          查看凭据
        </Button>
      }
    >
      请立即保存，关闭或刷新页面后无法再次查看。
    </Banner>
  );
}

export function NewCertificateAssetDialog({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const { addRequest, certificates } = usePortal();
  const toast = useToast();
  const settings = useSystemSettings();
  const [name, setName] = useState("");
  const [platform, setPlatform] = useState("Windows");
  const [reason, setReason] = useState("");
  const [config, setConfig] = useState<RequestConfigState>(() => requestConfigFrom());
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (open) {
      setName("");
      setPlatform("Windows");
      setReason("");
      setConfig(requestConfigFrom());
      setErr("");
    }
  }, [open]);
  const submit = async () => {
    const value = name.trim();
    if (value.length < 2 || value.length > 20) return setErr("证书名称需为 2–20 个字符");
    if (certificates.some((d) => d.name === value)) return setErr("与本人现有证书重名");
    const invalid = validateRequestConfig(config, [], settings.password_min_length);
    if (invalid) return setErr(invalid);
    setBusy(true);
    setErr("");
    try {
      await addRequest({
        kind: "new_certificate",
        certificateName: value,
        platform,
        reason: reason.trim(),
        validity_days: config.validityDays,
        vpn_credential_mode: config.vpnMode,
        vpn_password: config.vpnMode === "manual" ? config.vpnPassword : undefined,
        fixed_ip: config.fixedIp.trim(),
        requested_fixed_ip: config.fixedIp.trim(),
        requested_route_cidrs: config.requestedRoutes.map((route) => route.trim()).filter(Boolean),
      });
      onClose();
      toast({
        tone: "ok",
        title: "申请已提交",
        desc: "管理员将统一核实全部配置，批准并签发后可在证书中一次性查看初始凭据。",
      });
    } catch (cause) {
      setErr(requestFailureMessage(cause, "提交失败"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={open}
      onClose={onClose}
      title="申请新增证书"
      desc="申请时需提交密码方式、有效期、固定 IP 与访问网段；路由策略由管理员审批时统一配置。"
      width={680}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" loading={busy} onClick={() => void submit()}>
            提交申请
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {err && <Banner tone="warn">{err}</Banner>}
        <Field label="证书名称" required hint="2–20 个字符">
          <Input
            value={name}
            maxLength={20}
            onChange={(e) => setName(e.target.value)}
            autoComplete="off"
          />
        </Field>
        <Field label="类型 / 系统">
          <Select value={platform} onChange={(e) => setPlatform(e.target.value)}>
            {["Windows", "macOS", "Linux", "iOS", "Android"].map((p) => (
              <option key={p}>{p}</option>
            ))}
          </Select>
        </Field>
        <Field label="申请理由（可选）">
          <Textarea
            value={reason}
            maxLength={200}
            rows={2}
            onChange={(e) => setReason(e.target.value)}
          />
        </Field>
        <RequestConfigFields
          config={config}
          setConfig={setConfig}
          allowedRoutes={[]}
          passwordMinLength={settings.password_min_length}
        />
      </div>
    </Modal>
  );
}

export type CertificateTypeChoiceDialogProps = {
  open: boolean;
  onClose: () => void;
  onChooseNormal: () => void;
  onQuickIssued: (request: PortalRequest) => void;
  settings: ApiPortalSystemSettings;
  normalUsed: number;
  tempUsed: number;
};

/** 点击「申请新增证书」后的第一步：展示普通证书与临时证书的区别。 */
export function CertificateTypeChoiceDialog({
  open,
  onClose,
  onChooseNormal,
  onQuickIssued,
  settings,
  normalUsed,
  tempUsed,
}: CertificateTypeChoiceDialogProps) {
  const { quickRequest } = usePortal();
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  useEffect(() => {
    if (open) setErr("");
  }, [open]);
  const normalFull = normalUsed >= settings.certificate_limit_per_user;
  const tempReasons: string[] = [];
  if (!settings.temp_cert_enabled) tempReasons.push("临时证书未开放");
  if (!settings.temp_cert_allowed_routes?.length) tempReasons.push("管理员尚未配置开放网段");
  if (tempUsed >= settings.temp_cert_limit_per_user) tempReasons.push("临时证书数量已达上限");
  const tempDisabled = tempReasons.length > 0;

  const applyTemp = async () => {
    if (busy || tempDisabled) return;
    setBusy(true);
    setErr("");
    try {
      const res = await quickRequest();
      onClose();
      onQuickIssued(res.request);
    } catch (cause) {
      setErr(requestFailureMessage(cause, "临时证书申请失败"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={busy ? () => undefined : onClose}
      title="选择证书类型"
      desc="请选择要申请的证书类型；两类证书名额相互独立。"
      width={760}
      footer={
        <Button onClick={onClose} disabled={busy}>
          取消
        </Button>
      }
    >
      <div className="space-y-4">
        {err && <Banner tone="warn">{err}</Banner>}
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div className="flex flex-col rounded-lg border border-line bg-surface p-4">
            <div className="flex items-center justify-between gap-2">
              <h3 className="flex items-center gap-2 text-sm font-semibold text-ink">
                <ShieldCheck className="size-4 text-brand" />
                普通证书
              </h3>
              <Tag tone="neutral">需管理员审批</Tag>
            </div>
            <ul className="mt-3 space-y-1.5 text-xs text-ink-2">
              <li>需管理员审批后签发。</li>
              <li>有效期由申请人填写（1–3650 天），以最终审批结果为准。</li>
            </ul>
            <p className="mt-2 text-xs text-ink-3">
              当前名额：{normalUsed} / {settings.certificate_limit_per_user}（剩余{" "}
              {Math.max(0, settings.certificate_limit_per_user - normalUsed)}）
            </p>
            {normalFull && (
              <p className="mt-3 text-xs text-warn">
                普通证书名额已满（含预占），不能申请普通证书。
              </p>
            )}
            <div className="mt-auto pt-4">
              <Button
                variant="primary"
                className="w-full"
                disabled={normalFull}
                onClick={() => {
                  onClose();
                  onChooseNormal();
                }}
              >
                申请普通证书
              </Button>
            </div>
          </div>
          <div className="flex flex-col rounded-lg border border-line bg-surface p-4">
            <div className="flex items-center justify-between gap-2">
              <h3 className="flex items-center gap-2 text-sm font-semibold text-ink">
                <Zap className="size-4 text-brand" />
                临时证书
              </h3>
              <Tag tone="ok">免审批快速下发</Tag>
            </div>
            <ul className="mt-3 space-y-1.5 text-xs text-ink-2">
              <li>免审批，符合条件自动签发。</li>
              <li>有效期固定 {settings.temp_cert_validity_hours} 小时，到期后可续期。</li>
              <li>
                自动生成「用户名-temp-6位随机字母数字」名称与 VPN
                用户名；密码自动生成且不可修改，可随时在证书中再次查看。
              </li>
              <li>
                开放网段：
                {settings.temp_cert_allowed_routes?.length
                  ? settings.temp_cert_allowed_routes.join("、")
                  : "尚未配置"}
                ；当前名额：{tempUsed} / {settings.temp_cert_limit_per_user}。
              </li>
            </ul>
            {tempDisabled && (
              <p className="mt-3 text-xs text-warn">{tempReasons.join("；")}，不能申请临时证书。</p>
            )}
            <div className="mt-auto pt-4">
              <Button
                variant="primary"
                className="w-full"
                loading={busy}
                disabled={tempDisabled || busy}
                onClick={() => void applyTemp()}
              >
                申请临时证书
              </Button>
            </div>
          </div>
        </div>
      </div>
    </Modal>
  );
}

export function ReissueDialog({
  certificate,
  onClose,
}: {
  certificate: PortalCertificateAsset | null;
  onClose: () => void;
}) {
  const { addRequest } = usePortal();
  const toast = useToast();
  const settings = useSystemSettings();
  const [reason, setReason] = useState("");
  const [name, setName] = useState("");
  const [config, setConfig] = useState<RequestConfigState>(() => requestConfigFrom());
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (certificate) {
      setReason("");
      setName(certificate.name);
      setConfig(requestConfigFrom());
      setErr("");
    }
  }, [certificate]);
  const submit = async () => {
    if (!certificate) return;
    const trimmedName = name.trim();
    if (trimmedName.length < 2 || trimmedName.length > 64) {
      return setErr("证书名称须为 2–64 个字符");
    }
    const invalid = validateRequestConfig(config, [], settings.password_min_length);
    if (invalid) return setErr(invalid);
    setBusy(true);
    setErr("");
    try {
      await addRequest({
        kind: "reissue",
        certificateId: certificate.id,
        certificateName: trimmedName,
        platform: certificate.platform,
        reason:
          reason.trim() ||
          (certificate.certStatus === "failed"
            ? "之前签发失败，申请重新签发"
            : "证书即将到期或已过期，申请重签"),
        validity_days: config.validityDays,
        vpn_credential_mode: config.vpnMode,
        vpn_password: config.vpnMode === "manual" ? config.vpnPassword : undefined,
        fixed_ip: config.fixedIp.trim(),
        requested_fixed_ip: config.fixedIp.trim(),
        requested_route_cidrs: [],
      });
      onClose();
      toast({
        tone: "ok",
        title: "重签申请已提交",
        desc: "管理员将统一核实全部配置，批准并签发后可在证书中一次性查看初始凭据。",
      });
    } catch (cause) {
      setErr(requestFailureMessage(cause, "提交失败"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={!!certificate}
      onClose={onClose}
      title="申请证书重签"
      desc="重签需管理员审核，批准并签发后可在证书中一次性查看初始凭据。"
      width={680}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" loading={busy} onClick={() => void submit()}>
            提交申请
          </Button>
        </>
      }
    >
      {certificate && (
        <div className="space-y-4">
          {err && <Banner tone="warn">{err}</Banner>}
          <Banner tone="neutral">
            证书“{certificate.name}”当前证书状态：
            {certificate.certStatus === "failed"
              ? "签发失败，可重新申请签发"
              : certificate.certStatus === "expired"
                ? "已过期"
                : certificate.certStatus === "revoked"
                  ? "已吊销，旧证书与凭据已失效"
                  : certificate.certStatus === "disabled"
                    ? "已停用，可申请重签"
                    : "即将到期或不安全"}
            。重签将生成新证书，旧证书会被吊销。路由策略沿用证书现有配置，如需调整请联系管理员。
          </Banner>
          <Field label="证书名称" required hint="2–64 个字符，重签批准后生效">
            <Input
              value={name}
              maxLength={64}
              onChange={(e) => setName(e.target.value)}
              autoComplete="off"
            />
          </Field>
          <Field label="申请理由（可选）">
            <Textarea
              value={reason}
              maxLength={200}
              rows={2}
              onChange={(e) => setReason(e.target.value)}
            />
          </Field>
          <RequestConfigFields
            config={config}
            setConfig={setConfig}
            allowedRoutes={[]}
            passwordMinLength={settings.password_min_length}
            showRouteEditor={false}
            currentFixedIp={certificate.fixedIp ?? ""}
          />
        </div>
      )}
    </Modal>
  );
}
