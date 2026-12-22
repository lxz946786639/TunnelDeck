import { useEffect, useMemo, useRef, useState } from "react";
import { requestFailureMessage } from "../lib/format";
import { Button, Field, Input, Select, Textarea } from "../ds/primitives";
import { Banner } from "../ds/feedback";
import { Modal } from "../ds/overlay";
import { Tag } from "../ds/status";
import { cx } from "../ds/cx";
import { useOps, useRefreshOnOpsComplete } from "../state/ops";
import { useConfig } from "./ConfigStore";
import { useSystemSettings } from "../state/systemSettings";
import { count, useInventory, valid, type Asset } from "./Inventory";
import { PolicyEditor, PolicyFacts, Prechecks, ownerLabel } from "./PolicyForm";
import {
  createDevice,
  getDeviceRoutingPolicy,
  issuancePreview,
  issueCertificate,
  watchOperation,
} from "../api/admin";
import type { ApiOperation } from "../api/types";
import {
  defaultsFrom,
  draftFrom,
  normalize,
  precheck,
  resolve,
  type PolicyDraft,
  type Resolved,
} from "../state/policy";
import type { ApiPolicyRevision } from "../api/types";

const platforms = ["Windows", "macOS", "Linux", "iOS", "Android"];
const steps = ["目标与归属", "流量转发与 DNS", "预览与预检", "提交与任务状态"];
export const issuable = (d: Asset) => d.unissued || d.certStatus === "revoked" || !valid(d);

export type IssuePreset = {
  kind: "standalone" | "existing" | "user";
  deviceId?: string;
  purpose?: "签发" | "续期" | "密钥轮换";
  request_id?: string;
};

/** 统一签发流程：独立设备、已有设备与新建用户设备共用；全部走真实 API。 */
export default function IssueWizard({
  preset,
  onClose,
}: {
  preset: IssuePreset;
  onClose: () => void;
}) {
  const { users, devices, refresh } = useInventory();
  const { defaults } = useConfig();
  const settings = useSystemSettings();
  const { refresh: refreshOps } = useOps();
  const purpose = preset.purpose ?? "签发";
  const locked = !!preset.deviceId;
  useRefreshOnOpsComplete(() => refresh());
  const [step, go] = useState(0);
  const [kind, setKind] = useState(preset.kind);
  const [deviceId, pick] = useState(preset.deviceId ?? "");
  const [uid, setUid] = useState("");
  const [name, setName] = useState("");
  const [platform, setPlatform] = useState("Windows");
  const [memo, setMemo] = useState("");
  const [fixedIp, setFixedIp] = useState("");
  const [validityDays, setValidityDays] = useState(365);
  const [vpnMode, setVpnMode] = useState<"auto" | "manual">("auto");
  const [vpnPassword, setVpnPassword] = useState("");
  const [draft, setDraft] = useState<PolicyDraft>(() => draftFrom());
  const [busy, setBusy] = useState(false);
  const submitLock = useRef(false);
  const [error, setError] = useState("");
  const [blockers, setBlockers] = useState<string[]>([]);
  const [previewPolicy, setPreviewPolicy] = useState<Record<string, unknown> | null>(null);
  const [activePolicy, setActivePolicy] = useState<ApiPolicyRevision | null>(null);
  const [operation, setOperation] = useState<ApiOperation | null>(null);
  const existing = devices.find((d) => d.id === deviceId);
  const def = defaultsFrom(defaults);
  const rotation = purpose === "密钥轮换";
  const options = devices.filter((d) => issuable(d));
  const owner =
    kind === "user"
      ? users.find((u) => u.id === uid)
      : existing?.userId
        ? users.find((u) => u.id === existing.userId)
        : undefined;
  const isStandalone =
    kind === "standalone" || (kind === "existing" && !!existing && !existing.userId);
  const used = owner ? count(devices, owner.id) : 0;
  const deviceName = existing?.name ?? name.trim();

  useEffect(() => {
    let active = true;
    setActivePolicy(null);
    if (kind === "existing" && deviceId) {
      getDeviceRoutingPolicy(deviceId)
        .then((result) => { if (active) setActivePolicy(result.active_policy ?? null); })
        .catch(() => { if (active) setActivePolicy(null); });
    }
    return () => { active = false; };
  }, [kind, deviceId]);

  const lockedPolicy = activePolicy ? {
    mode: activePolicy.mode as Resolved["mode"],
    inherited: activePolicy.inherited,
    routes: activePolicy.route_cidrs ?? [],
    dns: activePolicy.dns_servers ?? [],
    dnsInherited: activePolicy.inherited,
    dhcp: activePolicy.bypass_dhcp,
    source: (activePolicy.inherited ? "服务端默认" : "管理员设置") as Resolved["source"],
  } as Resolved : null;
  const unhealthyPolicy = activePolicy?.result === "failed" || activePolicy?.result === "manual_recovery_required";
  const credentialProblem =
    !Number.isInteger(validityDays) || validityDays < 1 || validityDays > 3650
      ? "证书有效期需为 1–3650 天"
      : vpnMode === "manual" && vpnPassword.length < settings.password_min_length
        ? `手动 VPN 密码至少 ${settings.password_min_length} 位`
        : "";

  const problem = useMemo(() => {
    if (kind === "existing")
      return !existing
        ? "请选择设备"
        : existing.userId && !owner
          ? "所属用户不存在"
          : owner && ["disabled", "expired"].includes(owner.status)
            ? "所属用户已停用或到期，不能签发"
            : owner && used >= settings.device_limit_per_user && !rotation
              ? `所属用户已有 ${used}/${settings.device_limit_per_user} 台有效设备，达到上限，不能重新签发`
              : "";
    if (name.trim().length < 2 || name.trim().length > 40)
      return "设备名称需为 2–40 个字符";
    if (kind === "user" && !owner) return "请选择所属用户";
    if (owner && used >= settings.device_limit_per_user && !rotation)
      return `该用户已有 ${used}/${settings.device_limit_per_user} 台有效设备，达到上限，请先吊销不再使用的设备`;
    if (
      devices.some(
        (d) =>
          d.name === name.trim() &&
          d.certStatus !== "revoked" &&
          (kind === "user" ? d.userId === uid : !d.userId),
      )
    )
      return kind === "user" ? "与该用户现有设备重名" : "与现有独立设备重名";
    return credentialProblem;
  }, [kind, existing, owner, used, rotation, name, uid, devices, credentialProblem, settings.device_limit_per_user]);

  const resolved = lockedPolicy ?? resolve(draft, def);
  const checks = precheck(draft, resolved, {
    defaults: def,
    allowedRoutes: defaults?.allowed_routes ?? [],
    allowedDns: defaults?.allowed_dns ?? [],
  });
  const localBlockers = [...checks.filter((c) => c.tone === "bad"), ...(unhealthyPolicy ? ["当前路由策略版本需人工恢复，不能用于签发"] : [])];
  const policyBody = {
    mode: resolved?.mode ?? "full_tunnel",
    route_cidrs: resolved?.mode === "full_tunnel" ? [] : normalize(resolved?.routes ?? []),
    dns_servers: resolved?.dns ?? [],
    bypass_dhcp: resolved?.dhcp ?? false,
    inherited: resolved?.inherited ?? false,
  };

  const doPreview = async () => {
    setBusy(true);
    setError("");
    setBlockers([]);
    try {
      const result = await issuancePreview({
        user_id: owner?.id ?? null,
        device_id: kind === "existing" && existing ? existing.id : null,
        name: deviceName,
        platform,
        policy: activePolicy ? undefined : policyBody,
        policy_revision_id: activePolicy?.id,
        fixed_ip: fixedIp,
        validity_days: validityDays,
        vpn_credential_mode: vpnMode,
        vpn_password: vpnMode === "manual" ? vpnPassword : undefined,
      });
      setBlockers(result.blockers);
      setPreviewPolicy(result.policy);
      if (result.blockers.length === 0) go(3);
    } catch (cause) {
      setError(requestFailureMessage(cause, "预检失败"));
    } finally {
      setBusy(false);
    }
  };

  const submit = async () => {
    if (submitLock.current || busy || blockers.length || localBlockers.length || operation) return;
    submitLock.current = true;
    setBusy(true);
    setError("");
    try {
      let targetDeviceId: string | null = null;
      if (kind === "existing" && existing) {
        targetDeviceId = existing.id;
      } else {
        const created = await createDevice({
          user_id: kind === "user" ? uid || null : null,
          name: name.trim(),
          platform,
          note: memo,
        });
        targetDeviceId = created.device.id;
      }
      const result = await issueCertificate({
        user_id: kind === "user" ? uid || null : null,
        device_id: targetDeviceId,
        name: deviceName,
        platform,
        policy: activePolicy ? undefined : policyBody,
        policy_revision_id: activePolicy?.id,
        fixed_ip: fixedIp,
        purpose: rotation ? "rotate" : "issue",
        validity_days: validityDays,
        vpn_credential_mode: vpnMode,
        vpn_password: vpnMode === "manual" ? vpnPassword : undefined,
      });
      setOperation(result.operation);
      watchOperation(result.operation_id, (op) => {
        setOperation(op);
        if (["succeeded", "failed", "rolled_back", "partially_failed", "manual_recovery_required", "cancelled"].includes(op.state)) {
          void refresh();
          void refreshOps();
        }
      });
    } catch (cause) {
      setError(requestFailureMessage(cause, "签发任务创建失败"));
    } finally {
      submitLock.current = false;
      setBusy(false);
    }
  };

  const opState = operation?.state;
  const terminal = !!opState && ["succeeded", "failed", "rolled_back", "partially_failed", "manual_recovery_required", "cancelled"].includes(opState);

  return (
    <Modal
      open
      width={680}
      title={"签发向导 · " + (kind === "existing" ? "已有设备" : kind === "user" ? "用户新设备" : "独立设备")}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{terminal ? "关闭" : "取消"}</Button>
          {step < 3 && (
            <>
              {step > 0 && <Button onClick={() => go(step - 1)}>上一步</Button>}
              <Button
                variant="primary"
                loading={busy}
                disabled={
                  step === 0
                    ? !!problem
                    : step === 1
                      ? !resolved || localBlockers.length > 0
                      : false
                }
                onClick={() => (step === 2 ? void doPreview() : go(step + 1))}
              >
                {step === 2 ? "服务端预检" : "下一步"}
              </Button>
            </>
          )}
          {step === 3 && !terminal && (
            <Button variant="primary" loading={busy} disabled={blockers.length > 0 || !!operation} onClick={() => void submit()}>
              提交签发任务
            </Button>
          )}
        </>
      }
    >
      <div className="space-y-5">
        <div className="flex flex-wrap gap-2 text-xs">
          {steps.map((s, i) => (
            <span
              key={s}
              className={cx(
                "rounded-full border px-2.5 py-1",
                i === step ? "border-brand bg-brand-soft text-brand" : i < step ? "border-ok-line bg-ok-soft text-ok" : "border-line text-ink-3",
              )}
            >
              {i + 1}. {s}
            </span>
          ))}
        </div>
        {error && <Banner tone="bad">{error}</Banner>}
        {step === 0 && (
          <div className="space-y-4">
            {!locked && (
              <Field label="签发对象">
                <Select
                  value={kind}
                  onChange={(e) => {
                    setKind(e.target.value as IssuePreset["kind"]);
                    setDraft(draftFrom());
                  }}
                >
                  <option value="standalone">独立设备（不归属用户）</option>
                  <option value="user">为用户新建设备</option>
                  <option value="existing">为已有设备签发 / 重签</option>
                </Select>
              </Field>
            )}
            {kind === "existing" && (
              <Field label="选择设备" required error={problem && !existing ? problem : null}>
                <Select value={deviceId} onChange={(e) => pick(e.target.value)}>
                  <option value="">选择可签发设备…</option>
                  {options.map((d) => (
                    <option key={d.id} value={d.id}>
                      {d.name}（{ownerLabel(d.userId, users)} · {d.certStatus}）
                    </option>
                  ))}
                </Select>
              </Field>
            )}
            {kind === "user" && (
              <Field label="所属用户" required>
                <Select value={uid} onChange={(e) => setUid(e.target.value)}>
                  <option value="">选择用户…</option>
                  {users
                    .filter((u) => !["disabled", "expired"].includes(u.status))
                    .map((u) => (
                      <option key={u.id} value={u.id}>
                        {u.login}（{u.displayName}）
                      </option>
                    ))}
                </Select>
              </Field>
            )}
            {kind !== "existing" && (
              <>
                <Field label="设备名称" required error={name.trim() && problem ? problem : null}>
                  <Input value={name} onChange={(e) => setName(e.target.value)} placeholder="例如：办公笔记本" />
                </Field>
                <Field label={<span className="inline-flex items-center gap-1.5">平台 <Tag tone="neutral">标签</Tag></span>} hint="平台仅用于管理分类、筛选与审计，不限制证书使用；证书不能限制平台。">
                  <Select value={platform} onChange={(e) => setPlatform(e.target.value)}>
                    {platforms.map((p) => (
                      <option key={p} value={p}>
                        {p}
                      </option>
                    ))}
                  </Select>
                </Field>
                <Field label="备注" hint="可选，将记录在设备信息中">
                  <Textarea value={memo} onChange={(e) => setMemo(e.target.value)} />
                </Field>
              </>
            )}
            <Field label="固定 IP（可选）" hint="留空则从地址池动态分配">
              <Input value={fixedIp} onChange={(e) => setFixedIp(e.target.value)} placeholder="10.8.0.6" />
            </Field>
            <div className="space-y-3 rounded-md border border-line bg-subtle px-3 py-3">
              <p className="text-xs font-medium text-ink-3">证书与凭据</p>
              <Field label="证书有效期（天）" required hint="范围 1–3650 天，默认 365 天">
                <Input
                  type="number"
                  min={1}
                  max={3650}
                  value={validityDays}
                  onChange={(e) => setValidityDays(Number(e.target.value))}
                />
              </Field>
              <Field label="VPN 第二因素密码" hint="这是用户名密码登录的第二因素，不是证书私钥密码">
                <Select value={vpnMode} onChange={(e) => setVpnMode(e.target.value as "auto" | "manual")}>
                  <option value="auto">自动生成</option>
                  <option value="manual">管理员手动输入</option>
                </Select>
              </Field>
              {vpnMode === "manual" && (
                <Field label="手动密码" required error={vpnPassword && vpnPassword.length < settings.password_min_length ? `密码至少 ${settings.password_min_length} 位` : null} hint="明文不会写入任务输入、审计或 .ovpn；持久凭据仅保存哈希">
                  <Input
                    type="password"
                    value={vpnPassword}
                    onChange={(e) => setVpnPassword(e.target.value)}
                    autoComplete="new-password"
                    placeholder={`请输入至少 ${settings.password_min_length} 位密码`}
                  />
                </Field>
              )}
            </div>
            <div className="rounded-md border border-line bg-subtle px-3 py-2 text-sm text-ink-2">
              用途：{purpose} · 归属：{isStandalone ? "独立设备" : ownerLabel(owner?.id, users)} · 已用设备额度：{used}/{settings.device_limit_per_user}
            </div>
          </div>
        )}
        {step === 1 && (
          <div className="space-y-4">
            {activePolicy ? (
              <>
                <Banner tone="neutral">
                  已有设备复用当前路由策略版本 v{activePolicy.version}，不再单独配置流量转发与 DNS。
                  {activePolicy.result === "pending" ? " 已冻结，待证书签发后生效。" : ""}
                  需要调整时请先通过“路由策略”抽屉修改。
                </Banner>
                <PolicyFacts resolved={resolved!} />
                {unhealthyPolicy && <Banner tone="bad">当前策略版本需人工恢复，不能用于签发。</Banner>}
              </>
            ) : (
              <>
                <PolicyEditor draft={draft} onChange={setDraft} defaults={def} />
                <Prechecks checks={checks} />
              </>
            )}
          </div>
        )}
        {step === 2 && (
          <div className="space-y-4">
            <Banner tone="neutral">
              以下信息来自服务端预检（{purpose}{rotation ? " · 密钥轮换" : ""}）。预检不会创建任何记录。
            </Banner>
            <PolicyFacts resolved={resolved} />
            <div className="rounded-md border border-line bg-subtle px-3 py-2 text-sm text-ink-2">
              <p className="mb-1 text-xs text-ink-3">证书与凭据摘要</p>
              <p>有效期：{validityDays} 天 · 固定 IP：{fixedIp.trim() || "动态分配"}</p>
              <p>VPN 密码：{vpnMode === "auto" ? "自动生成" : "管理员手动输入"}</p>
              <p className="mt-1 text-xs text-ink-3">预览不展示密码明文。</p>
            </div>
            {previewPolicy && (
              <div className="rounded-md border border-line bg-subtle px-3 py-2">
                <p className="mb-1 text-xs text-ink-3">规范化策略（服务端）</p>
                <pre className="overflow-x-auto font-mono text-xs">{JSON.stringify(previewPolicy, null, 2)}</pre>
              </div>
            )}
            {blockers.length > 0 && (
              <Banner tone="bad" title="存在阻止项，无法提交">
                <ul className="list-disc pl-5">
                  {blockers.map((b) => (
                    <li key={b}>{b}</li>
                  ))}
                </ul>
              </Banner>
            )}
            {blockers.length === 0 && (
              <Banner tone="ok">预检通过，可提交签发任务。任务将依次执行：校验 → 设备 → 额度 → 策略 → IP → 签发 → 核验 → CCD → CRL → 启用 → 审计。</Banner>
            )}
          </div>
        )}
        {step === 3 && (
          <div className="space-y-4">
            {!operation ? (
              <Banner tone="neutral">尚未提交。点击下方按钮创建签发任务。</Banner>
            ) : (
              <>
                <div className="flex items-center gap-2">
                  <Tag tone={opState === "succeeded" ? "ok" : terminal ? "bad" : "brand"}>
                    {opState === "succeeded"
                      ? "签发成功"
                      : opState === "failed"
                        ? "签发失败"
                        : opState === "running"
                          ? "执行中"
                          : opState === "queued"
                            ? "排队中"
                            : opState ?? "已提交"}
                  </Tag>
                  <span className="font-mono text-xs text-ink-3">{operation.id}</span>
                </div>
                {operation.error_message && <Banner tone="bad">{operation.error_message}</Banner>}
                {terminal && opState === "succeeded" && (
                  <Banner tone="ok">
                    证书已签发，设备配置已就绪。可在设备页下载配置。
                    {Boolean(
                      operation.result &&
                        typeof operation.result === "object" &&
                        "vpn_username" in operation.result &&
                        (operation.result as { vpn_username?: string }).vpn_username !== undefined,
                    ) && (
                      <span className="mt-1 block text-xs">
                      {preset?.request_id
                        ? "VPN 密码已设置：用户可在门户申请界面一次性查看。"
                        : "VPN 密码已设置：管理员可在设备列表或详情查看初始密码。"}
                      </span>
                    )}
                  </Banner>
                )}
                {terminal && opState !== "succeeded" && (
                  <Banner tone="warn">任务未成功完成，请在运维管理中查看任务详情与步骤记录。</Banner>
                )}
              </>
            )}
          </div>
        )}
      </div>
    </Modal>
  );
}
