import { useMemo, useState } from "react";
import { uuid } from "../lib/uuid";
import { Button, Field, Input, Select, Textarea } from "../ds/primitives";
import { Banner } from "../ds/feedback";
import { Modal } from "../ds/overlay";
import { DemoBadge, Tag, Unverified } from "../ds/status";
import { cx } from "../ds/cx";
import { fmtDateTime } from "../lib/format";
import { record } from "../state/system";
import { useSession } from "../state/session";
import type { Device } from "../data/mock";
import {
  applied,
  defaultsFrom,
  draftFrom,
  nextVersion,
  precheck,
  resolve,
  routeErrors,
  summary,
  type Policy,
  type PolicyDraft,
} from "../state/policy";
import { useConfig } from "./ConfigStore";
import { active, count, newAsset, now, serial, useInventory, valid, type Asset } from "./Inventory";
import { PolicyEditor, PolicyFacts, Prechecks, ScenarioSelect, ownerLabel } from "./PolicyForm";
import { createDevice } from "../api/admin";

const API_MODE = import.meta.env.VITE_API_MODE === "true" && import.meta.env.VITE_DEMO_MODE !== "true";

export type IssuePreset = {
  kind: "standalone" | "existing" | "user";
  deviceId?: string;
  purpose?: "签发" | "续期" | "密钥轮换";
};
const platforms: Device["platform"][] = ["Windows", "macOS", "Linux", "iOS", "Android"];
const steps = ["目标与归属", "流量转发与 DNS", "预览与预检", "提交与任务状态"];
export const issuable = (d: Asset) => d.unissued || d.certStatus === "revoked" || !valid(d);

/** 统一签发流程：独立设备、已有设备与新建用户设备共用。 */
export default function IssueWizard({
  preset,
  onClose,
}: {
  preset: IssuePreset;
  onClose: () => void;
}) {
  const { users, devices, setDevices, pending, run } = useInventory();
  const { values, demo } = useConfig();
  const { session } = useSession();
  const defaults = defaultsFrom(values, demo);
  const purpose = preset.purpose ?? "签发";
  const locked = !!preset.deviceId;
  const [step, go] = useState(0);
  const [kind, setKind] = useState(preset.kind);
  const [deviceId, pick] = useState(preset.deviceId ?? "");
  const [uid, setUid] = useState("");
  const [name, setName] = useState("");
  const [platform, setPlatform] = useState<Device["platform"]>("Linux");
  const [memo, setMemo] = useState("");
  const existing = devices.find((d) => d.id === deviceId);
  const [draft, setDraft] = useState<PolicyDraft>(() => draftFrom(existing && applied(existing)));
  const [scenario, setScenario] = useState("");
  const [outcome, setOutcome] = useState("");
  const cn = useMemo(() => "td-dev-" + uuid().slice(0, 8), []);
  const rotation = purpose === "密钥轮换";
  const options = devices.filter((d) => issuable(d) && !pending(d.id));
  const owner =
    kind === "user"
      ? users.find((u) => u.id === uid)
      : existing?.userId
        ? users.find((u) => u.id === existing.userId)
        : undefined;
  const isStandalone =
    kind === "standalone" || (kind === "existing" && !!existing && !existing.userId);
  const used = owner ? count(devices, owner.id) : 0;
  const reissue = kind === "existing" && existing && existing.certStatus === "revoked";
  const problem =
    kind === "existing"
      ? !existing
        ? "请选择设备"
        : pending(existing.id) || (owner && pending(owner.id))
          ? "该设备或所属用户有任务执行中"
          : existing.userId && (!owner || !active(owner))
            ? "所属用户已停用或到期，不能签发"
            : owner && reissue && used >= 3
              ? `所属用户已有 ${used}/3 台有效设备，达到上限，不能重新签发`
              : ""
      : name.trim().length < 2 || name.trim().length > 20
        ? "设备名称需为 2–20 个字符"
        : kind === "user" && !owner
          ? "请选择所属用户"
          : owner && used >= 3
            ? `该用户已有 ${used}/3 台有效设备，达到上限，请先吊销不再使用的设备`
            : owner && pending(owner.id)
              ? "该用户有任务执行中"
              : devices.some(
                    (d) =>
                      d.name === name.trim() &&
                      d.certStatus !== "revoked" &&
                      (kind === "user" ? d.userId === uid : !d.userId),
                  )
                ? kind === "user"
                  ? "与该用户现有设备重名"
                  : "与现有独立设备重名"
                : "";
  const resolved = resolve(draft, defaults);
  const checks = precheck(draft, resolved, { defaults, values, demo, scenario });
  const blockers = checks.filter((c) => c.tone === "bad");
  const policyError =
    (draft.mode === "split" && routeErrors(draft.routes).some(Boolean)) ||
    (draft.dnsMode === "override" && !draft.dns.length);
  const version = existing ? nextVersion(existing) : 1;
  const label = isStandalone ? "独立设备" : (owner?.login ?? "未选择用户");
  const deviceName = existing?.name ?? name.trim();

  function submit() {
    if (problem || !resolved || blockers.length) return;
    let d: Asset;
    if (kind === "existing" && existing) d = existing;
    else {
      d = { ...newAsset(kind === "user" ? uid : "", name.trim(), platform), certCN: cn };
      if (isStandalone && memo.trim()) d.memo = memo.trim();
      if (API_MODE) {
        void createDevice({ user_id: kind === "user" ? uid : null, name: name.trim(), platform, note: isStandalone ? memo.trim() : "" })
          .then((result) => {
            const mapped = result.device;
            setDevices((xs) => [{ ...d, id: mapped.id }, ...xs]);
          })
          .catch(() => {
            setDevices((xs) => [d, ...xs]);
          });
      } else {
        setDevices((xs) => [d, ...xs]);
      }
    }
    const at = now();
    const policy: Policy = {
      ...resolved,
      version,
      by: session!.login,
      at,
      reason: purpose,
      result: "已应用",
    };
    const auditTarget = `${label} · ${d.id}`;
    record(
      session!.login,
      "策略版本创建",
      auditTarget,
      `v${version} · ${summary(resolved)} · ${resolved.source}`,
      "已受理",
    );
    run(
      [d.id, ...(d.userId ? [d.userId] : [])],
      {
        title: `${isStandalone ? "独立设备" : "证书"}${purpose} · ${d.name}`,
        category: "策略签发",
        target: `${label} · ${d.name} · ${d.certCN} · 策略 v${version} ${summary(resolved)}`,
        auditAction: isStandalone ? `独立设备${purpose}` : `证书${purpose}`,
        auditTarget,
        auditDiff: `策略 v${version} · ${summary(resolved)}；配置回读一致后开放下载`,
        steps: [
          isStandalone ? "确认设备与归属（独立设备）" : `确认设备与归属（${label} · ${used}/3）`,
          `固化路由策略版本 v${version}`,
          "预留 CN / 可选固定 IP",
          purpose === "续期"
            ? "续期并核验证书（同 CN）"
            : rotation
              ? "生成新 CN 并核验证证书"
              : "签发并核验证证书",
          "写入客户端配置（CCD）",
          "回读 PKI / CRL / CCD / 地址",
          "开放配置下载",
        ],
        checkStep: (i) =>
          outcome === "ccd" && i === 4
            ? "客户端配置写入失败（E-CCD-WRITE）：证书可能已签发，但配置下载未开放"
            : outcome === "readback" && i === 5
              ? "回读不一致（E-CCD-READBACK）：证书已签发，配置下载未开放"
              : undefined,
      },
      (op) => {
        const signed = op.steps[3]?.status === "done";
        if (!signed) return;
        const ok = op.status === "succeeded";
        const t = op.updatedAt;
        const end = Math.min(
          Date.parse(owner?.expiresAt || "9999-01-01"),
          Date.parse(t) + 365 * 86400000,
        );
        setDevices((xs) =>
          xs.map((x) => {
            if (x.id !== d.id) return x;
            const { events, history, policies, ...previous } = x;
            return {
              ...x,
              unissued: false,
              failed: false,
              disconnected: true,
              certCN: rotation ? cn : x.certCN,
              certSerial: serial(),
              certStatus: end - Date.parse(t) <= 30 * 86400000 ? "expiring" : "valid",
              notBefore: t,
              notAfter: new Date(end).toISOString(),
              configReady: ok,
              issuedPolicy: version,
              appliedPolicy: ok
                ? version
                : purpose === "续期" || rotation
                  ? x.appliedPolicy
                  : undefined,
              policies: [
                {
                  ...policy,
                  result: ok ? "已应用" : "已签发，配置未就绪",
                  appliedAt: ok ? t : undefined,
                },
                ...(policies ?? []).map((p) =>
                  ok && p.version === x.appliedPolicy ? { ...p, result: "已被替代" as const } : p,
                ),
              ],
              events: [
                `${fmtDateTime(t)} · ${isStandalone ? "独立设备" : ""}${purpose}${ok ? "" : "（客户端配置未就绪）"}`,
                ...(events ?? []),
              ],
              history: x.unissued
                ? history
                : [{ ...previous, certStatus: "revoked" as const }, ...(history ?? [])],
            };
          }),
        );
      },
    );
    onClose();
  }
  const canNext = step === 0 ? !problem : step === 1 ? !policyError : true;
  return (
    <Modal
      open
      width={760}
      onClose={onClose}
      title={
        purpose === "续期"
          ? "续期并调整策略"
          : purpose === "密钥轮换"
            ? "密钥轮换并调整策略"
            : "签发证书"
      }
      desc="演示数据 · 签发以后台任务执行，任务成功且配置回读一致后才开放配置下载。"
      footer={
        <>
          <Button onClick={step ? () => go(step - 1) : onClose}>{step ? "上一步" : "取消"}</Button>
          {step < 2 ? (
            <Button variant="primary" disabled={!canNext} onClick={() => go(step + 1)}>
              下一步
            </Button>
          ) : (
            <Button
              variant="primary"
              disabled={!!problem || !resolved || !!blockers.length}
              onClick={submit}
            >
              确认{purpose}
            </Button>
          )}
        </>
      }
    >
      <ol className="mb-5 grid grid-cols-4 gap-2 text-xs" aria-label="签发步骤">
        {steps.map((s, i) => (
          <li
            key={s}
            aria-current={i === step ? "step" : undefined}
            className={cx(
              "border-t-2 pt-1.5",
              i < step
                ? "border-ok text-ink-2"
                : i === step
                  ? "border-brand font-medium text-brand"
                  : "border-line text-ink-3",
            )}
          >
            {i + 1}. {s}
          </li>
        ))}
      </ol>
      {step === 0 && (
        <div className="space-y-4">
          {!locked && (
            <div className="grid gap-2 sm:grid-cols-3" role="radiogroup" aria-label="签发目标">
              {(
                [
                  [
                    "standalone",
                    "新建独立设备并签发",
                    "不关联用户，不占用户 3 台额度，仅管理员管理。",
                  ],
                  ["existing", "选择已有设备", "为未签发、已吊销或已过期的设备签发新证书。"],
                  ["user", "新建用户设备", "关联本地用户，计入该用户 3 台额度。"],
                ] as const
              ).map(([k, t, d]) => (
                <label
                  key={k}
                  className={cx(
                    "flex cursor-pointer gap-2 rounded-md border p-3 text-sm",
                    kind === k ? "border-brand bg-brand-soft/50" : "border-line-strong",
                  )}
                >
                  <input
                    type="radio"
                    name="issue-kind"
                    className="mt-0.5 accent-brand"
                    checked={kind === k}
                    onChange={() => setKind(k)}
                  />
                  <span>
                    <span className="block font-medium">{t}</span>
                    <span className="mt-1 block text-xs text-ink-2">{d}</span>
                  </span>
                </label>
              ))}
            </div>
          )}
          {kind === "existing" ? (
            <>
              {!locked && (
                <Field label="设备" required>
                  <Select
                    value={deviceId}
                    onChange={(e) => {
                      pick(e.target.value);
                      const d = devices.find((x) => x.id === e.target.value);
                      setDraft(draftFrom(d && (applied(d) ?? d.policies?.[0])));
                    }}
                  >
                    <option value="">请选择未签发、已吊销或已过期的设备</option>
                    {options.map((d) => (
                      <option key={d.id} value={d.id}>
                        {d.name} · {ownerLabel(d, users)} ·{" "}
                        {d.unissued ? "未签发" : d.certStatus === "revoked" ? "已吊销" : "已过期"}
                      </option>
                    ))}
                  </Select>
                </Field>
              )}
              {existing && (
                <div className="rounded-md border border-line bg-subtle p-3 text-sm">
                  <p className="font-medium">
                    {existing.name} · {existing.platform} ·{" "}
                    <span className="font-mono">{existing.id}</span>
                  </p>
                  <p className="mt-1 text-ink-2">
                    归属：
                    {existing.userId ? (
                      <>
                        {owner?.login ?? "未知用户"} · 有效设备 {used}/3
                      </>
                    ) : (
                      <>
                        <Tag tone="brand">独立设备</Tag> 不关联用户，不占用户额度，仅管理员管理
                      </>
                    )}
                  </p>
                </div>
              )}
            </>
          ) : (
            <div className="grid gap-4 sm:grid-cols-2">
              {kind === "user" && (
                <Field
                  label="所属用户"
                  required
                  hint={owner ? `当前有效设备 ${used}/3` : undefined}
                >
                  <Select value={uid} onChange={(e) => setUid(e.target.value)}>
                    <option value="">请选择</option>
                    {users.filter(active).map((u) => (
                      <option key={u.id} value={u.id}>
                        {u.login} · {u.displayName}（{count(devices, u.id)}/3）
                      </option>
                    ))}
                  </Select>
                </Field>
              )}
              <Field label="设备名称" required hint="2–20 个字符">
                <Input value={name} maxLength={20} onChange={(e) => setName(e.target.value)} />
              </Field>
              <Field label="类型 / 系统">
                <Select
                  value={platform}
                  onChange={(e) => setPlatform(e.target.value as Device["platform"])}
                >
                  {platforms.map((p) => (
                    <option key={p}>{p}</option>
                  ))}
                </Select>
              </Field>
              {kind === "standalone" && (
                <Field label="用途 / 责任人备注（可选）" hint="仅供管理员识别，不代表绑定任何用户">
                  <Textarea
                    value={memo}
                    maxLength={80}
                    rows={2}
                    placeholder="请勿填写密码或密钥"
                    onChange={(e) => setMemo(e.target.value)}
                  />
                </Field>
              )}
            </div>
          )}
          {kind === "standalone" && (
            <Banner tone="neutral">
              独立设备不关联任何本地用户，不占用户 3
              台额度，不出现在普通用户门户，仅管理员可查看与管理。
            </Banner>
          )}
          {problem && (kind === "existing" ? !!existing : !!name.trim()) && (
            <Banner tone={problem.includes("上限") ? "bad" : "warn"}>{problem}</Banner>
          )}
        </div>
      )}
      {step === 1 && <PolicyEditor draft={draft} onChange={setDraft} defaults={defaults} />}
      {step === 2 && (
        <div className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="rounded-md border border-line p-3 text-sm">
              <p className="mb-2 text-xs text-ink-3">签发目标</p>
              <p className="font-medium">{deviceName}</p>
              <p className="mt-1">
                归属：{isStandalone ? <Tag tone="brand">独立设备</Tag> : `${label}（${used}/3）`}
              </p>
              <p className="mt-1">
                预期 CN：
                <span className="font-mono">{existing && !rotation ? existing.certCN : cn}</span>
              </p>
              <p className="mt-1">
                固定 IP：
                {existing?.fixedIp ? (
                  existing.fixedIp + "（演示）"
                ) : (
                  <Unverified kind="未配置" note="可在网络管理设置，地址池待核实" />
                )}
              </p>
            </div>
            <div className="rounded-md border border-line p-3 text-sm">
              <p className="mb-2 flex items-center gap-2 text-xs text-ink-3">
                将推送到客户端的配置摘要 <DemoBadge />
              </p>
              {resolved ? (
                <PolicyFacts p={resolved} version={version} />
              ) : (
                <Unverified note="服务端默认值待核实" />
              )}
            </div>
          </div>
          <Prechecks items={checks} />
          {blockers.length > 0 && (
            <Banner tone="bad" title="预检未通过，暂不能签发">
              {blockers.map((b) => b.text).join("；")}
              。请按提示前往网络管理、服务配置处理后重试预检。
            </Banner>
          )}
          <div className="grid gap-3 sm:grid-cols-2">
            <ScenarioSelect value={scenario} set={setScenario} />
            <Field label="评审演示 · 模拟任务结果">
              <Select value={outcome} onChange={(e) => setOutcome(e.target.value)}>
                <option value="">全部步骤通过</option>
                <option value="ccd">CCD 写入失败</option>
                <option value="readback">配置回读不一致</option>
              </Select>
            </Field>
          </div>
          <p className="text-xs text-ink-2">
            确认后创建可追踪任务：确认设备与归属 → 固化策略版本 → 预留 CN → 签发并核验证书 →
            写入客户端配置 → 回读 → 开放配置下载。不显示私钥、完整配置文件或客户端配置原文。
          </p>
        </div>
      )}
    </Modal>
  );
}
