import { useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { Button, Checkbox, DescList, Field, Input, Select } from "../ds/primitives";
import { Banner } from "../ds/feedback";
import { Drawer } from "../ds/overlay";
import { Tag } from "../ds/status";
import { cx } from "../ds/cx";
import { fmtDateTime, requestFailureMessage } from "../lib/format";
import {
  defaultsFrom,
  diff as policyDiff,
  dnsText,
  draftFrom,
  modeTextOf,
  normalize,
  precheck,
  resolve,
  routeErrors,
  routeText,
  summary,
  type Check,
  type Defaults,
  type PolicyDraft,
  type PolicyMode,
  type Resolved,
} from "../state/policy";
import { useConfig } from "./ConfigStore";
import { useOps } from "../state/ops";
import { applyRoutingPolicy, previewRoutingPolicy } from "../api/admin";
import type { ApiNetworkDefaults, ApiPolicyRevision } from "../api/types";

const modes: { key: PolicyDraft["mode"]; title: string; desc: string }[] = [
  {
    key: "inherit",
    title: "继承服务端默认",
    desc: "按当前默认值生成新版本，后续默认变化不会自动修改此证书。",
  },
  {
    key: "full_tunnel",
    title: "转发全部 IPv4 流量",
    desc: "客户端 IPv4 默认流量经 VPN；IPv6 行为需按目标客户端验证。",
  },
  {
    key: "split_tunnel",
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
  const allowed = defaults?.allowedRoutes ?? [];
  const errors = routeErrors(draft.routes, allowed);
  const available = allowed.filter((r) => !draft.routes.includes(r));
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
                onChange={() => set({ mode: m.key, ...(m.key === "inherit" ? { routes: [], dhcp: false } : draft.mode === "inherit" ? { routes: defaults?.routes ?? [], dhcp: false } : {}) })}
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
          {defaults
            ? modeTextOf(defaults.mode) + "；路由 " + (defaults.routes.join("、") || "无") + "；DNS " + (defaults.dns.join("、") || "无")
            : "尚未配置，请先在网络管理中保存默认值"}
        </div>
      )}
      {draft.mode !== "inherit" && resolvedMode === "full_tunnel" && (
        <div className="flex items-center justify-between gap-3 rounded-md border border-line px-3 py-2">
          <div>
            <p className="text-sm font-medium">DHCP 路由兼容</p>
            <p className="text-xs text-ink-2">为依赖 DHCP 的客户端附加路由处理；仅在转发全部流量时可用。</p>
          </div>
          <Checkbox
            checked={draft.dhcp}
            disabled={resolvedMode !== "full_tunnel"}
            onChange={(v) => set({ dhcp: v })}
            label={draft.dhcp ? "已启用" : "未启用"}
          />
        </div>
      )}
      {draft.mode !== "inherit" && resolvedMode === "split_tunnel" && (
        <Field
          label="推送网段（IPv4 CIDR，每行一个）"
          error={errors.find(Boolean) ?? null}
          hint={
            allowed.length
              ? "只能选择服务端批准的路由范围；当前批准 " + allowed.length + " 个网段"
              : "服务端尚未配置批准路由，请先在网络管理中设置"
          }
        >
          <div className="space-y-2">
            {draft.routes.map((r, i) => (
              <div key={i} className="flex items-center gap-2">
                <Input
                  value={r}
                  placeholder="198.51.100.0/26"
                  invalid={!!errors[i]}
                  onChange={(e) => {
                    const next = [...draft.routes];
                    next[i] = e.target.value;
                    set({ routes: next });
                  }}
                />
                <Button
                  variant="ghost"
                  size="sm"
                  icon={<Trash2 size={14} />}
                  aria-label="删除该行"
                  onClick={() => set({ routes: draft.routes.filter((_, j) => j !== i) })}
                />
              </div>
            ))}
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                icon={<Plus size={14} />}
                onClick={() => set({ routes: [...draft.routes, ""] })}
              >
                添加网段
              </Button>
              {available.length > 0 && (
                <Select
                  aria-label="从批准范围选择"
                  value=""
                  onChange={(e) => {
                    if (e.target.value) set({ routes: [...draft.routes, e.target.value] });
                  }}
                >
                  <option value="">从批准范围选择…</option>
                  {available.map((r) => (
                    <option key={r} value={r}>
                      {r}
                    </option>
                  ))}
                </Select>
              )}
            </div>
          </div>
        </Field>
      )}
      <Field
        label="DNS 推送"
        hint="覆盖时至少选择一个 DNS 地址；服务端配置了批准 DNS 范围时严格校验，留空则不限制。继承时使用服务端默认 DNS。"
      >
        <div className="space-y-2">
          <label className="flex items-center gap-2 text-sm">
            <input
              type="radio"
              className="accent-brand"
              checked={draft.dnsMode === "inherit"}
              onChange={() => set({ dnsMode: "inherit" })}
            />
            继承服务端默认 DNS
          </label>
          <label className="flex items-center gap-2 text-sm">
            <input
              type="radio"
              className="accent-brand"
              checked={draft.dnsMode === "override"}
              onChange={() => set({ dnsMode: "override", dns: draft.dns.length ? draft.dns : [] })}
            />
            覆盖 DNS
          </label>
          {draft.dnsMode === "override" && (
            <div className="space-y-2 pl-6">
              {draft.dns.map((d, i) => (
                <div key={i} className="flex items-center gap-2">
                  <Input
                    value={d}
                    placeholder="10.20.0.53"
                    onChange={(e) => {
                      const next = [...draft.dns];
                      next[i] = e.target.value;
                      set({ dns: next });
                    }}
                  />
                  <Button
                    variant="ghost"
                    size="sm"
                    icon={<Trash2 size={14} />}
                    aria-label="删除该 DNS"
                    onClick={() => set({ dns: draft.dns.filter((_, j) => j !== i) })}
                  />
                </div>
              ))}
              <Button
                size="sm"
                icon={<Plus size={14} />}
                onClick={() => set({ dns: [...draft.dns, ""] })}
              >
                添加 DNS
              </Button>
            </div>
          )}
        </div>
      </Field>
    </div>
  );
}

/** 预检结果列表。 */
export function Prechecks({ checks }: { checks: Check[] }) {
  return (
    <ul className="space-y-2">
      {checks.map((c) => (
        <li
          key={c.name}
          className={cx(
            "flex items-start gap-2 rounded-md border px-3 py-2 text-sm",
            c.tone === "ok"
              ? "border-ok-line bg-ok-soft"
              : c.tone === "warn"
                ? "border-warn-line bg-warn-soft"
                : "border-bad-line bg-bad-soft",
          )}
        >
          <Tag tone={c.tone === "ok" ? "ok" : c.tone === "warn" ? "warn" : "bad"} noIcon>
            {c.tone === "ok" ? "通过" : c.tone === "warn" ? "注意" : "阻止"}
          </Tag>
          <span className="min-w-0">
            <span className="block font-medium">{c.name}</span>
            <span className="block text-ink-2">{c.text}</span>
          </span>
        </li>
      ))}
    </ul>
  );
}

const policyPending = (revision: ApiPolicyRevision) => !revision.applied_at && revision.result !== "failed";

/** 策略事实摘要（只读）。 */
export function PolicyFacts({ resolved }: { resolved: Resolved | null }) {
  if (!resolved)
    return (
      <Banner tone="warn">服务端默认值尚未配置，无法解析继承策略。请先在网络管理中保存默认值。</Banner>
    );
  return (
    <DescList
      items={[
        { label: "模式", value: modeTextOf(resolved.mode) + (resolved.inherited ? "（继承）" : "") },
        { label: "路由", value: routeText(resolved) },
        { label: "DNS", value: dnsText(resolved) },
        { label: "DHCP 兼容", value: resolved.dhcp ? "启用" : "未启用" },
        { label: "来源", value: resolved.source },
      ]}
    />
  );
}

/** 归属标签。 */
export function ownerLabel(userId: string | undefined, users: { id: string; login: string }[]) {
  if (!userId) return "独立证书";
  return users.find((u) => u.id === userId)?.login ?? "未知用户";
}

type PolicyAdjustProps = {
  certificateId: string;
  certificateName: string;
  current?: ApiPolicyRevision;
  revisions?: ApiPolicyRevision[];
  onClose: () => void;
  onApplied?: (operationId: string) => void;
};

/** 证书策略调整弹窗：预览 → 确认 → 提交真实 apply 任务。 */
export function PolicyAdjust({ certificateId, certificateName, current, revisions = [], onClose, onApplied }: PolicyAdjustProps) {
  const config = useConfig();
  const ops = useOps();
  const defaults = config?.defaults ?? null;
  const routeCidrs = (config?.serverRoutes ?? []).map((r) => r.cidr);
  const refresh = ops?.refresh;
  const [draft, setDraft] = useState<PolicyDraft>(() =>
    current
      ? {
          mode: current.inherited ? "inherit" : (current.mode as PolicyMode),
          routes: [...current.route_cidrs],
          dnsMode: current.inherited ? "inherit" : "override",
          dns: [...current.dns_servers],
          dhcp: current.bypass_dhcp,
        }
      : draftFrom(),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [preview, setPreview] = useState<{ policy: Record<string, unknown> } | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [editing, setEditing] = useState(false);
  const def = defaultsFrom(defaults, routeCidrs);
  const resolved = resolve(draft, def);
  const checks = precheck(draft, resolved, {
    defaults: def,
    allowedRoutes: defaults?.allowed_routes ?? [],
    allowedDns: defaults?.allowed_dns ?? [],
  });
  const blockers = checks.filter((c) => c.tone === "bad");
  const changed =
    !current ||
    JSON.stringify({
      mode: resolved?.mode,
      routes: normalize(resolved?.routes ?? []),
      dns: resolved?.dns ?? [],
      dhcp: resolved?.dhcp ?? false,
    }) !==
      JSON.stringify({
        mode: current.mode,
        routes: normalize(current.route_cidrs),
        dns: current.dns_servers,
        dhcp: current.bypass_dhcp,
      });

  const doPreview = async () => {
    setBusy(true);
    setError("");
    try {
      const result = await previewRoutingPolicy(certificateId, {
        mode: resolved?.mode ?? "full_tunnel",
        route_cidrs: resolved?.mode === "full_tunnel" ? [] : normalize(resolved?.routes ?? []),
        dns_servers: resolved?.dns ?? [],
        bypass_dhcp: resolved?.dhcp ?? false,
        inherited: resolved?.inherited ?? false,
      });
      setPreview(result);
    } catch (cause) {
      setError(requestFailureMessage(cause, "预检失败"));
    } finally {
      setBusy(false);
    }
  };

  const doApply = async () => {
    setBusy(true);
    setError("");
    try {
      const result = await applyRoutingPolicy(certificateId, {
        mode: resolved?.mode ?? "full_tunnel",
        route_cidrs: resolved?.mode === "full_tunnel" ? [] : normalize(resolved?.routes ?? []),
        dns_servers: resolved?.dns ?? [],
        bypass_dhcp: resolved?.dhcp ?? false,
        inherited: resolved?.inherited ?? false,
      });
      await refresh();
      onApplied?.(result.operation_id);
      onClose();
    } catch (cause) {
      setError(requestFailureMessage(cause, "策略应用任务创建失败"));
    } finally {
      setBusy(false);
    }
  };

  const diffs = resolved ? policyDiff(current ? {
    mode: current.mode as PolicyMode,
    inherited: current.inherited,
    routes: current.route_cidrs,
    dns: current.dns_servers,
    dnsInherited: current.inherited,
    dhcp: current.bypass_dhcp,
    source: (current.source === "admin_custom" ? "管理员设置" : "服务端默认") as "服务端默认" | "管理员设置",
  } : undefined, resolved) : [];

  const currentResolved: Resolved | null = current
    ? {
        mode: current.mode as PolicyMode,
        inherited: current.inherited,
        routes: current.route_cidrs,
        dns: current.dns_servers,
        dnsInherited: current.inherited,
        dhcp: current.bypass_dhcp,
        source: current.source === "admin_custom" ? "管理员设置" : "服务端默认",
      }
    : null;

  return (
    <Drawer
      open
      width={720}
      title={"路由策略 · " + certificateName}
      subtitle={editing ? "修改策略后需预检并创建应用任务" : "查看当前生效策略与版本历史"}
      onClose={onClose}
      footer={
        editing ? (
          <>
            <Button onClick={() => setEditing(false)}>返回查看</Button>
            {!confirming ? (
              <Button
                variant="primary"
                loading={busy}
                disabled={!resolved || blockers.length > 0 || (!changed && !(current && policyPending(current)))}
                onClick={() => void doPreview()}
              >
                预检
              </Button>
            ) : (
              <Button variant="danger" loading={busy} onClick={() => void doApply()}>
                确认应用
              </Button>
            )}
          </>
        ) : (
          <Button variant="primary" onClick={() => setEditing(true)}>
            修改路由策略
          </Button>
        )
      }
    >
      {error && <Banner tone="bad">{error}</Banner>}
      {!editing ? (
        <div className="space-y-5">
          <div className="rounded-md border border-line bg-subtle px-3 py-2 text-sm">
            <p className="font-medium">
              当前策略版本：{current ? "v" + current.version : "无"}
            </p>
            <p className="mt-1 text-xs text-ink-3">
              {current
        ? policyPending(current)
          ? "已冻结，待证书签发后生效 · " + fmtDateTime(current.created_at)
          : "已应用 · " + fmtDateTime(current.applied_at ?? current.created_at)
        : "该证书尚未生成路由策略版本"}
            </p>
          </div>
          <div>
            <p className="mb-2 text-sm font-medium">当前策略</p>
            <PolicyFacts resolved={currentResolved} />
          </div>
          <div>
            <p className="mb-2 text-sm font-medium">路由策略版本历史</p>
            <PolicyHistory revisions={revisions} />
          </div>
        </div>
      ) : (
        <div className="space-y-5">
          <Banner tone="neutral">
            策略变更生成新版本并由后台任务应用；应用前不会写入任何证书配置。当前版本：
            {current ? "v" + current.version + "（" + fmtDateTime(current.created_at) + "）" : "无"}
          </Banner>
          <PolicyEditor draft={draft} onChange={setDraft} defaults={def} />
          {resolved && (
            <div className="space-y-2">
              <p className="text-sm font-medium">解析结果</p>
              <PolicyFacts resolved={resolved} />
              {diffs.length > 0 && (
                <ul className="list-disc space-y-1 pl-5 text-sm text-ink-2">
                  {diffs.map((d) => (
                    <li key={d}>{d}</li>
                  ))}
                </ul>
              )}
            </div>
          )}
          {preview && (
            <div className="space-y-2">
              <p className="text-sm font-medium">服务端预检</p>
              <DescList
                cols={1}
                items={[
                  {
                    label: "规范化策略",
                    value: (
                      <span className="font-mono text-xs">
                        {JSON.stringify(preview.policy)}
                      </span>
                    ),
                  },
                ]}
              />
              {!confirming && (
                <Button variant="primary" size="sm" onClick={() => setConfirming(true)}>
                  预检通过，继续确认
                </Button>
              )}
            </div>
          )}
          {!preview && !confirming && <Prechecks checks={checks} />}
          {confirming && (
            <Banner tone="warn" title="确认应用策略">
              将为证书「{certificateName}」创建策略应用任务。若证书当前在线，新配置在下次连接后生效。
            </Banner>
          )}
        </div>
      )}
    </Drawer>
  );
}

/** 策略版本历史（只读）。 */
export function PolicyHistory({ revisions }: { revisions: ApiPolicyRevision[] }) {
  if (!revisions.length)
    return <Banner tone="neutral">该证书暂无策略版本记录。</Banner>;
  return (
    <ul className="space-y-2">
      {revisions.map((r) => (
        <li key={r.id} className="rounded-md border border-line px-3 py-2 text-sm">
          <div className="flex items-center justify-between gap-2">
            <span className="font-medium">v{r.version}</span>
            <span className="text-xs text-ink-3">{fmtDateTime(r.created_at)}</span>
          </div>
          <p className="mt-1 text-xs text-ink-2">
            {modeTextOf(r.mode as PolicyMode)} · 路由 {r.route_cidrs.join("、") || "无"} · DNS{" "}
            {r.dns_servers.join("、") || "无"} · {r.inherited ? "继承" : "自定义"} · {r.source}
            {r.applied_at
              ? " · 已应用于 " + fmtDateTime(r.applied_at)
              : r.result === "pending"
                ? " · 待签发后应用"
                : r.result === "failed"
                  ? " · 应用失败"
                  : ""}
          </p>
        </li>
      ))}
    </ul>
  );
}

export { defaultsFrom, draftFrom, normalize, precheck, resolve };