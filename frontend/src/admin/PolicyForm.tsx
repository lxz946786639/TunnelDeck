import { useState, type ReactNode } from "react";
import { Plus, Trash2, ArrowRight } from "lucide-react";
import { Button, Checkbox, DescList, Field, Input, Segmented, Select } from "../ds/primitives";
import { Banner } from "../ds/feedback";
import { ConfirmDialog, Modal } from "../ds/overlay";
import { Tag, Unverified, DemoBadge } from "../ds/status";
import { cx } from "../ds/cx";
import { Link } from "../lib/router";
import { fmtDateTime } from "../lib/format";
import { record } from "../state/system";
import { useSession } from "../state/session";
import type { SubmitSpec } from "../state/ops";
import {
  applied,
  approvedDns,
  approvedRoutes,
  defaultsFrom,
  diff,
  dnsText,
  draftFrom,
  issued,
  modeText,
  nextVersion,
  precheck,
  resolve,
  routeErrors,
  routeText,
  summary,
  type Check,
  type Defaults,
  type Policy,
  type PolicyDraft,
  type Resolved,
} from "../state/policy";
import { useConfig } from "./ConfigStore";
import { now, useInventory, type Asset } from "./Inventory";

const modes: { key: PolicyDraft["mode"]; title: string; desc: string }[] = [
  {
    key: "inherit",
    title: "继承服务端默认",
    desc: "按当前默认值生成新版本，后续默认变化不会自动修改此证书。",
  },
  {
    key: "full",
    title: "转发全部 IPv4 流量",
    desc: "客户端 IPv4 默认流量经 VPN；IPv6 行为需按目标客户端验证。",
  },
  {
    key: "split",
    title: "仅转发指定网段",
    desc: "只推送列出的批准网段；列表为空时仅保留 VPN 内网可达。",
  },
];

/** 结构化路由/DNS控件：不提供原始指令、网关、metric 或脚本输入。 */
export function PolicyEditor({
  draft,
  onChange,
  defaults,
}: {
  draft: PolicyDraft;
  onChange: (d: PolicyDraft) => void;
  defaults: Defaults;
}) {
  const set = (patch: Partial<PolicyDraft>) => onChange({ ...draft, ...patch });
  const errors = routeErrors(draft.routes);
  const available = approvedRoutes.filter((r) => !draft.routes.includes(r));
  const resolvedMode = draft.mode === "inherit" ? defaults?.mode : draft.mode;
  return (
    <div className="space-y-5">
      <fieldset>
        <legend className="mb-2 text-sm font-medium">流量转发</legend>
        <div className="grid gap-2 sm:grid-cols-3">
          {modes.map((m) => (
            <label
              key={m.key}
              className={cx(
                "flex cursor-pointer gap-2 rounded-md border p-3 text-sm",
                draft.mode === m.key ? "border-brand bg-brand-soft/50" : "border-line-strong",
              )}
            >
              <input
                type="radio"
                name="policy-mode"
                className="mt-0.5 accent-brand"
                checked={draft.mode === m.key}
                onChange={() => set({ mode: m.key })}
              />
              <span>
                <span className="block font-medium">{m.title}</span>
                <span className="mt-1 block text-xs text-ink-2">{m.desc}</span>
              </span>
            </label>
          ))}
        </div>
      </fieldset>
      {draft.mode === "inherit" && (
        <div className="rounded-md border border-line bg-subtle px-3 py-2 text-sm">
          当前服务端默认：
          {defaults ? (
            <>
              {defaults.mode === "full" ? "转发全部 IPv4 流量" : "仅转发指定网段"} ·{" "}
              {defaults.mode === "full" ? "默认路由经 VPN" : defaults.routes.join("、") || "不额外推送业务网段"}{" "}
              <DemoBadge />
            </>
          ) : (
            <>
              <Unverified note="网络管理中开启演示沙箱后可查看演示默认值" /> 将阻断签发预检
            </>
          )}
        </div>
      )}
      {resolvedMode === "full" && draft.mode === "full" && (
        <Checkbox
          checked={draft.dhcp}
          onChange={(v) => set({ dhcp: v })}
          label="受控高级项：兼容 DHCP 路由处理（待按客户端验证）"
        />
      )}
      {draft.mode === "split" && (
        <div className="space-y-2">
          <p className="text-sm font-medium">指定网段</p>
          {draft.routes.map((r, i) => (
            <div key={i}>
              <div className="flex items-center gap-2">
                <Input
                  aria-label={`网段 ${i + 1}`}
                  className="font-mono"
                  invalid={!!errors[i]}
                  value={r}
                  placeholder="例如 198.51.100.0/26"
                  onChange={(e) =>
                    set({ routes: draft.routes.map((x, j) => (j === i ? e.target.value : x)) })
                  }
                />
                <Button
                  variant="ghost"
                  aria-label={`删除网段 ${i + 1}`}
                  icon={<Trash2 size={14} />}
                  onClick={() => set({ routes: draft.routes.filter((_, j) => j !== i) })}
                />
              </div>
              {errors[i] && (
                <p className="mt-1 text-xs text-bad" role="alert">
                  {errors[i]}
                </p>
              )}
            </div>
          ))}
          <div className="flex flex-wrap gap-2">
            <Button size="sm" icon={<Plus size={14} />} onClick={() => set({ routes: [...draft.routes, ""] })}>
              添加网段
            </Button>
            <Select
              aria-label="从批准网段添加"
              className="w-52"
              value=""
              onChange={(e) => e.target.value && set({ routes: [...draft.routes, e.target.value] })}
            >
              <option value="">从批准网段添加</option>
              {available.map((r) => (
                <option key={r}>{r}</option>
              ))}
            </Select>
          </div>
          <p className="text-xs text-ink-2">
            列表为空表示不额外推送业务网段，仅保留 VPN 内网可达。批准网段为演示数据，生产白名单待核实。
          </p>
        </div>
      )}
      <fieldset className="space-y-2">
        <legend className="mb-2 text-sm font-medium">DNS</legend>
        <Segmented
          value={draft.dnsMode}
          onChange={(k) => set({ dnsMode: k as PolicyDraft["dnsMode"] })}
          options={[
            { key: "inherit", label: "继承服务端默认" },
            { key: "override", label: "覆盖" },
          ]}
        />
        {draft.dnsMode === "inherit" ? (
          <p className="text-sm text-ink-2">
            签发时默认 DNS：{defaults ? defaults.dns.join("、") || "不推送 DNS" : <Unverified />}
          </p>
        ) : (
          <div className="flex flex-wrap gap-4">
            {approvedDns.map((a) => (
              <Checkbox
                key={a}
                checked={draft.dns.includes(a)}
                onChange={(v) =>
                  set({ dns: v ? [...draft.dns, a] : draft.dns.filter((x) => x !== a) })
                }
                label={<span className="font-mono">{a}</span>}
              />
            ))}
            <span className="w-full text-xs text-ink-2">仅可选择批准 DNS（演示数据，生产地址待核实）。</span>
          </div>
        )}
      </fieldset>
    </div>
  );
}

const tones = { ok: "通过", warn: "警告", bad: "阻断" } as const;
export function Prechecks({ items }: { items: Check[] }) {
  return (
    <ul className="divide-y divide-line rounded-md border border-line">
      {items.map((c) => (
        <li key={c.name} className="flex flex-wrap items-start gap-x-3 gap-y-1 px-3 py-2 text-sm">
          <Tag tone={c.tone}>{tones[c.tone]}</Tag>
          <span className="w-32 shrink-0 font-medium">{c.name}</span>
          <span className="min-w-0 flex-1 text-ink-2">{c.text}</span>
          {c.to && c.tone !== "ok" && (
            <Link to={c.to} className="text-xs text-brand">
              前往处理
            </Link>
          )}
        </li>
      ))}
    </ul>
  );
}

export function PolicyFacts({ p, version, extra }: { p: Resolved; version?: number; extra?: ReactNode }) {
  return (
    <DescList
      cols={1}
      items={[
        { label: "流量模式", value: modeText(p) },
        { label: "路由（规范化）", value: <span className="break-all">{routeText(p)}</span> },
        { label: "DNS", value: dnsText(p) },
        {
          label: "策略版本 / 来源",
          value: (
            <>
              {version ? "v" + version : "—"} · {p.source}
              {extra}
            </>
          ),
        },
      ]}
    />
  );
}

export const scenarios = [
  ["", "按当前演示配置"],
  ["phase0", "模拟：阶段 0 能力未验证"],
  ["conflict", "模拟：全局配置存在冲突推送"],
] as const;
export function ScenarioSelect({ value, set }: { value: string; set: (v: string) => void }) {
  return (
    <Field label="评审演示 · 预检场景">
      <Select value={value} onChange={(e) => set(e.target.value)}>
        {scenarios.map(([k, v]) => (
          <option key={k} value={k}>
            {v}
          </option>
        ))}
      </Select>
    </Field>
  );
}

export const ownerLabel = (d: Asset, users: { id: string; login: string }[]) =>
  d.userId ? (users.find((u) => u.id === d.userId)?.login ?? "未知用户") : "独立设备";

/** 签发后调整策略或重试写入客户端配置；均以后台任务执行。 */
export function PolicyAdjust({
  device,
  retry,
  onClose,
}: {
  device: Asset;
  retry?: boolean;
  onClose: () => void;
}) {
  const { users, sessions, stale, run, setDevices } = useInventory();
  const { values, demo } = useConfig();
  const { session } = useSession();
  const defaults = defaultsFrom(values, demo);
  const current = applied(device),
    base = retry ? issued(device) : current;
  const [draft, setDraft] = useState<PolicyDraft>(() => draftFrom(base));
  const [stage, setStage] = useState<"edit" | "review">(retry ? "review" : "edit");
  const [scenario, setScenario] = useState("");
  const [outcome, setOutcome] = useState<NonNullable<SubmitSpec["outcome"]>>("success");
  const [confirm, ask] = useState(false);
  const next = retry && base ? base : resolve(draft, defaults);
  const checks = precheck(retry && base ? draftFrom(base) : draft, next, { defaults, values, demo, scenario });
  const blockers = checks.filter((c) => c.tone === "bad");
  const owner = ownerLabel(device, users);
  const live = sessions.filter((c) => c.deviceId === device.id && !c.endedAt);
  const version = retry && base ? base.version : nextVersion(device);
  const changes = next ? diff(current, next) : [];
  const editErrors =
    (draft.mode === "split" && routeErrors(draft.routes).some(Boolean)) ||
    (draft.dnsMode === "override" && !draft.dns.length);
  function submit() {
    if (!next || blockers.length) return;
    const at = now();
    const policy: Policy = {
      ...next,
      version,
      by: session!.login,
      at: retry && base ? base.at : at,
      reason: retry ? (base?.reason ?? "签发") : "调整策略",
      result: "已应用",
    };
    const keys = [device.id, ...(device.userId ? [device.userId] : [])];
    const target = `${owner} · ${device.id}`;
    if (!retry)
      record(session!.login, "策略版本创建", target, `v${version} · ${summary(next)} · ${next.source}`, "已受理");
    run(
      keys,
      {
        title: `${retry ? "重试写入客户端配置" : "策略应用"} · ${device.name} · v${version}`,
        category: "策略应用",
        target: `${owner} · ${device.name} · ${device.certCN} · 策略 v${current?.version ?? "无"} → v${version}`,
        auditAction: retry ? "重试策略应用" : "策略应用",
        auditTarget: target,
        auditDiff: `策略 v${version} · ${summary(next)}；${live.length ? "既有会话待重连" : "下次连接生效"}`,
        steps: retry
          ? [`校验策略 v${version}`, "备份旧 CCD", "原子写入目标 CN", "回读 PKI / CRL / CCD / 地址", "开放配置下载"]
          : ["校验策略", `创建新版本 v${version}`, "备份旧 CCD", "原子写入目标 CN", "回读配置", "提交已应用版本"],
        outcome,
        failAt: retry ? 2 : 3,
        rollbackTarget: `旧 CCD（${current ? "策略 v" + current.version : "无已应用配置"}）`,
        failDetail: "原子写入目标 CN 后回读不一致（E-CCD-WRITE）",
      },
      (op) => {
        const ok = op.status === "succeeded";
        const result: Policy["result"] = ok
          ? "已应用"
          : op.status === "rolled_back"
            ? "应用失败，已回滚"
            : op.status === "manual_recovery_required"
              ? "需人工恢复"
              : (base?.result ?? "应用失败，已回滚");
        setDevices((xs) =>
          xs.map((x) => {
            if (x.id !== device.id) return x;
            const old = (x.policies ?? []).filter((p) => !(retry && p.version === version));
            return {
              ...x,
              policies: [
                { ...policy, result, appliedAt: ok ? op.updatedAt : undefined },
                ...old.map((p) => (ok && p.version === x.appliedPolicy ? { ...p, result: "已被替代" as const } : p)),
              ],
              appliedPolicy: ok ? version : x.appliedPolicy,
              configReady: ok ? true : op.status === "manual_recovery_required" ? false : x.configReady,
              events: [`${fmtDateTime(op.updatedAt)} · 策略 v${version} ${result}`, ...(x.events ?? [])],
            };
          }),
        );
        if (op.status === "rolled_back")
          record(op.initiator, "策略回滚", target, `v${version} 未生效，已恢复旧 CCD`, "已回滚", "后台任务", op.id);
      },
    );
    onClose();
  }
  return (
    <>
      <Modal
        open={!confirm}
        width={720}
        onClose={onClose}
        title={retry ? "重试写入客户端配置 · " + device.name : "调整路由/DNS策略 · " + device.name}
        desc={`${owner === "独立设备" ? "独立设备 · 仅管理员管理" : "用户设备 · " + owner} · 演示数据 · 当前 ${current ? "v" + current.version + " " + summary(current) : "无已应用策略"}`}
        footer={
          stage === "edit" ? (
            <>
              <Button onClick={onClose}>取消</Button>
              <Button variant="primary" disabled={editErrors} onClick={() => setStage("review")}>
                查看差异与预检
              </Button>
            </>
          ) : (
            <>
              {!retry && <Button onClick={() => setStage("edit")}>返回编辑</Button>}
              <Button onClick={onClose}>稍后处理</Button>
              <Button variant="primary" disabled={!next || !!blockers.length} onClick={() => ask(true)}>
                确认应用
              </Button>
            </>
          )
        }
      >
        {stage === "edit" ? (
          <PolicyEditor draft={draft} onChange={setDraft} defaults={defaults} />
        ) : (
          <div className="space-y-4">
            {retry ? (
              <Banner tone="warn" title="证书已签发，客户端配置未就绪">
                将按签发时策略 v{version} 重新写入并回读客户端配置，不创建新版本。
              </Banner>
            ) : (
              <div className="grid gap-3 sm:grid-cols-[1fr_auto_1fr] sm:items-start">
                <div className="rounded-md border border-line p-3">
                  <p className="mb-2 text-xs text-ink-3">旧版本 {current ? "v" + current.version : "（无）"}</p>
                  {current ? <PolicyFacts p={current} version={current.version} /> : "无已应用策略"}
                </div>
                <ArrowRight className="mx-auto mt-8 hidden text-ink-3 sm:block" size={16} />
                <div className="rounded-md border border-brand-line p-3">
                  <p className="mb-2 text-xs text-ink-3">新版本 v{version}</p>
                  {next ? <PolicyFacts p={next} version={version} /> : <Unverified />}
                </div>
              </div>
            )}
            <div>
              <h3 className="mb-1 text-sm font-semibold">差异摘要</h3>
              <ul className="list-disc space-y-0.5 pl-5 text-sm text-ink-2">
                {(retry ? ["重新写入 v" + version + "，策略内容不变"] : changes).map((c) => (
                  <li key={c}>{c}</li>
                ))}
                <li>
                  影响范围：仅此设备的客户端配置。
                  {stale
                    ? "会话状态未知。"
                    : live.length
                      ? `当前 ${live.length} 条在线会话将保持旧配置，应用后显示“已应用，待重连”。`
                      : "设备离线，配置就绪后下次连接生效。"}
                </li>
              </ul>
            </div>
            <Prechecks items={checks} />
            <div className="grid gap-3 sm:grid-cols-2">
              <ScenarioSelect value={scenario} set={setScenario} />
              <Field label="评审演示 · 模拟应用结果">
                <Select value={outcome} onChange={(e) => setOutcome(e.target.value as typeof outcome)}>
                  <option value="success">写入与回读通过</option>
                  <option value="fail_rollback">CCD 写入失败，回滚旧 CCD</option>
                  <option value="manual">回滚旧 CCD 失败，转人工恢复</option>
                </Select>
              </Field>
            </div>
          </div>
        )}
      </Modal>
      <ConfirmDialog
        open={confirm}
        spec={{
          title: retry ? "确认重试写入客户端配置" : "确认应用路由/DNS策略",
          target: `${owner} · ${device.name} · ${device.certCN} · v${current?.version ?? "无"} → v${version}`,
          impact: [
            ...(retry ? [] : changes),
            "应用只更新客户端配置，不会保证正在建立的连接自动切换。",
            "写入前备份旧 CCD；失败时回滚旧 CCD 并复验，回滚失败转人工恢复。",
          ],
          interruption: live.length ? "既有会话需重连后才会使用新策略。" : undefined,
          confirmLabel: "提交应用任务",
        }}
        blocked={blockers[0]?.text}
        onCancel={() => ask(false)}
        onConfirm={submit}
      />
    </>
  );
}
