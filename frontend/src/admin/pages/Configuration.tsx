import { useEffect, useState } from "react";
import { RotateCcw, Save, Network, Server, Radar } from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
  DescList,
  Field,
  Input,
  PageHeader,
  Select,
  Tabs,
} from "../../ds/primitives";
import { Banner } from "../../ds/feedback";
import { Modal, ConfirmDialog } from "../../ds/overlay";
import { Tag } from "../../ds/status";
import { DataTable } from "../../ds/table";
import { useOps } from "../../state/ops";
import { fmtDateTime } from "../../lib/format";
import {
  getNetworkDefaults,
  saveNetworkDefaults,
  getPoolUsage,
  getNatStatus,
  applyNetworkDefaults,
  discoverNetwork,
  runNetworkDiscover,
  listServerConfigRevisions,
  previewServerConfig,
  applyServerConfig,
  rollbackServerConfig,
  type ApiServerConfigRevision,
} from "../../api/admin";
import type { ApiNetworkDefaults, ApiPoolUsage, ApiHostProbeResult } from "../../api/types";

const blankDefaults = (): ApiNetworkDefaults => ({
  route_cidrs: [],
  dns_servers: [],
  allowed_routes: [],
  allowed_dns: [],
  nat_enabled: false,
  nat_chain: "TunnelDeck",
  forward_enabled: false,
});

function stringList(value: unknown): string[] {
  if (Array.isArray(value)) return value.filter((item): item is string => typeof item === "string");
  if (typeof value === "string") return cidrList(value);
  return [];
}

function normalizeDefaults(value: unknown): ApiNetworkDefaults {
  const raw = (value && typeof value === "object" ? value : {}) as Record<string, unknown>;
  const base = blankDefaults();
  return {
    route_cidrs: stringList(raw.route_cidrs),
    dns_servers: stringList(raw.dns_servers),
    allowed_routes: stringList(raw.allowed_routes),
    allowed_dns: stringList(raw.allowed_dns),
    nat_enabled: typeof raw.nat_enabled === "boolean" ? raw.nat_enabled : base.nat_enabled,
    nat_chain: typeof raw.nat_chain === "string" ? raw.nat_chain : base.nat_chain,
    forward_enabled: typeof raw.forward_enabled === "boolean" ? raw.forward_enabled : base.forward_enabled,
    updated_at: typeof raw.updated_at === "string" ? raw.updated_at : undefined,
  };
}

function cidrList(value: string): string[] {
  return value
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

/* ---------------- 网络管理 ---------------- */
function NetworkPanel() {
  const { refresh } = useOps();
  const [defaults, setDefaults] = useState<ApiNetworkDefaults>(blankDefaults());
  const [loading, setLoading] = useState(true);
  const [pool, setPool] = useState<ApiPoolUsage | null>(null);
  const [nat, setNat] = useState<{ enabled: boolean; chain: string; forward_enabled: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const [applyOpen, setApplyOpen] = useState(false);
  const [probe, setProbe] = useState<ApiHostProbeResult | null>(null);
  const [probeBusy, setProbeBusy] = useState(false);
  const [probeError, setProbeError] = useState("");

  const load = async () => {
    setLoading(true);
    setError("");
    try {
      const [defaultsResult, poolResult, natResult] = await Promise.all([
        getNetworkDefaults(),
        getPoolUsage().catch(() => null),
        getNatStatus().catch(() => null),
      ]);
      setDefaults(normalizeDefaults(defaultsResult?.defaults));
      setPool(poolResult?.pool ?? null);
      setNat(natResult?.nat ?? null);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "网络配置读取失败");
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => {
    void load();
    void loadProbe();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const save = async () => {
    setBusy(true);
    setError("");
    try {
      await saveNetworkDefaults(defaults);
      setSaved(true);
      await load();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "网络默认值保存失败");
    } finally {
      setBusy(false);
    }
  };

  const doApply = async () => {
    setBusy(true);
    setError("");
    try {
      await applyNetworkDefaults([]);
      await refresh();
      setApplyOpen(false);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "网络应用任务创建失败");
    } finally {
      setBusy(false);
    }
  };

  const loadProbe = async () => {
    try {
      const result = await discoverNetwork();
      setProbe(result?.probe ?? null);
    } catch {
      // 没有历史采集结果时静默忽略，不打扰手工填写流程。
      setProbe(null);
    }
  };

  const runProbe = async () => {
    setProbeBusy(true);
    setProbeError("");
    try {
      const result = await runNetworkDiscover();
      setProbe(result?.probe ?? null);
    } catch (cause) {
      setProbeError(cause instanceof Error ? cause.message : "宿主网络探测执行失败");
    } finally {
      setProbeBusy(false);
    }
  };

  const mergeUnique = (current: string[], incoming: string[]): string[] => {
    const merged = [...current];
    for (const item of incoming) {
      if (item && !merged.includes(item)) merged.push(item);
    }
    return merged;
  };

  return (
    <div className="space-y-4">
      {error && <Banner tone="bad">{error}</Banner>}
      {saved && <Banner tone="ok">网络默认值已保存。已签发证书不会回写，新签发设备将使用新默认值。</Banner>}
      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader
            title="默认路由与 DNS"
            desc="签发时“继承服务端默认”的来源；保存后不回写已签发证书。"
          />
          <div className="space-y-4 px-4 py-4">
            <Field
              label="默认推送路由（IPv4 CIDR，每行一个）"
              hint="留空表示不额外推送业务网段，仅保留 VPN 内网可达"
            >
              <textarea
                className="min-h-24 w-full rounded-md border border-line-strong bg-surface px-2.5 py-2 font-mono text-sm outline-none focus:border-brand focus:ring-2 focus:ring-brand/15"
                value={defaults.route_cidrs.join("\n")}
                onChange={(e) => setDefaults({ ...defaults, route_cidrs: cidrList(e.target.value) })}
              />
            </Field>
            <Field label="默认 DNS（每行一个）">
              <textarea
                className="min-h-16 w-full rounded-md border border-line-strong bg-surface px-2.5 py-2 font-mono text-sm outline-none focus:border-brand focus:ring-2 focus:ring-brand/15"
                value={defaults.dns_servers.join("\n")}
                onChange={(e) => setDefaults({ ...defaults, dns_servers: cidrList(e.target.value) })}
              />
            </Field>
            <Field
              label="批准路由范围（每行一个）"
              hint="证书级策略只允许选择此范围内的网段"
            >
              <textarea
                className="min-h-24 w-full rounded-md border border-line-strong bg-surface px-2.5 py-2 font-mono text-sm outline-none focus:border-brand focus:ring-2 focus:ring-brand/15"
                value={defaults.allowed_routes.join("\n")}
                onChange={(e) => setDefaults({ ...defaults, allowed_routes: cidrList(e.target.value) })}
              />
            </Field>
            <Field label="批准 DNS 范围（每行一个）">
              <textarea
                className="min-h-16 w-full rounded-md border border-line-strong bg-surface px-2.5 py-2 font-mono text-sm outline-none focus:border-brand focus:ring-2 focus:ring-brand/15"
                value={defaults.allowed_dns.join("\n")}
                onChange={(e) => setDefaults({ ...defaults, allowed_dns: cidrList(e.target.value) })}
              />
            </Field>
            <div className="flex flex-wrap items-center gap-4">
              <label className="flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  className="size-4 accent-brand"
                  checked={defaults.nat_enabled}
                  onChange={(e) => setDefaults({ ...defaults, nat_enabled: e.target.checked })}
                />
                启用 NAT（地址伪装）
              </label>
              <label className="flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  className="size-4 accent-brand"
                  checked={defaults.forward_enabled}
                  onChange={(e) => setDefaults({ ...defaults, forward_enabled: e.target.checked })}
                />
                启用内核转发
              </label>
              <Field label="NAT 规则链">
                <Input
                  className="w-44"
                  value={defaults.nat_chain}
                  onChange={(e) => setDefaults({ ...defaults, nat_chain: e.target.value })}
                />
              </Field>
            </div>
            <Button variant="primary" icon={<Save size={15} />} loading={busy} onClick={() => void save()}>
              保存默认值
            </Button>
          </div>
        </Card>
        <Card>
          <CardHeader
            title="自动发现宿主机路由 / DNS"
            desc="在宿主机上运行一次性采集容器（自动创建、自动删除），结果仅作为建议，需手动填入并保存。"
            extra={
              <Button
                size="sm"
                variant="primary"
                icon={<Radar size={14} />}
                loading={probeBusy}
                onClick={() => void runProbe()}
              >
                检测网络路由
              </Button>
            }
          />
          <div className="space-y-3 px-4 py-4">
            {probeError && <Banner tone="bad">{probeError}</Banner>}
            {!probeError && !probe && (
              <div className="text-sm text-ink-2">
                尚未采集。点击“检测网络路由”在宿主机上发现业务网段与 DNS；采集容器执行后自动删除。
              </div>
            )}
            {probe && probe.exists && (
              <>
                <div className="flex flex-wrap items-center gap-2 text-sm text-ink-2">
                  <Tag tone={probe.fresh ? "ok" : "warn"}>
                    {probe.fresh ? "采集结果新鲜" : "采集结果较旧"}
                  </Tag>
                  {probe.collected_at && <span>采集时间：{fmtDateTime(probe.collected_at)}</span>}
                  <span>路由 {probe.routes.length} 条 · DNS {probe.dns.length} 个</span>
                </div>
                <div className="grid gap-3 sm:grid-cols-2">
                  <div>
                    <div className="mb-1 text-xs font-medium text-ink-2">发现的路由（CIDR）</div>
                    <div className="max-h-40 overflow-auto rounded-md border border-line bg-subtle px-2.5 py-2 font-mono text-sm">
                      {probe.routes.length ? probe.routes.join("\n") : "（无）"}
                    </div>
                  </div>
                  <div>
                    <div className="mb-1 text-xs font-medium text-ink-2">发现的 DNS</div>
                    <div className="max-h-40 overflow-auto rounded-md border border-line bg-subtle px-2.5 py-2 font-mono text-sm">
                      {probe.dns.length ? probe.dns.join("\n") : "（无）"}
                    </div>
                  </div>
                </div>
                <div className="flex flex-wrap gap-2">
                  <Button
                    size="sm"
                    disabled={!probe.routes.length}
                    onClick={() => setDefaults({ ...defaults, route_cidrs: mergeUnique(defaults.route_cidrs, probe.routes) })}
                  >
                    填入默认推送路由
                  </Button>
                  <Button
                    size="sm"
                    disabled={!probe.dns.length}
                    onClick={() => setDefaults({ ...defaults, dns_servers: mergeUnique(defaults.dns_servers, probe.dns) })}
                  >
                    填入默认 DNS
                  </Button>
                  <Button
                    size="sm"
                    disabled={!probe.routes.length}
                    onClick={() => setDefaults({ ...defaults, allowed_routes: mergeUnique(defaults.allowed_routes, probe.routes) })}
                  >
                    填入批准路由范围
                  </Button>
                </div>
                <div className="text-xs text-ink-2">填入仅更新左侧表单，不会自动保存或下发。</div>
              </>
            )}
            {probe && !probe.exists && (
              <div className="text-sm text-ink-2">暂无采集结果，点击“检测网络路由”开始首次采集。</div>
            )}
          </div>
        </Card>
        <div className="space-y-4">
          <Card>
            <CardHeader
              title="地址池用量"
              desc="实际占用来自数据库分配记录"
              extra={
                nat && (
                  <Tag tone={nat.enabled && nat.forward_enabled ? "ok" : "warn"}>
                    {nat.enabled && nat.forward_enabled ? "NAT 已生效" : "NAT 未完全生效"}
                  </Tag>
                )
              }
            />
            {pool ? (
              <div className="px-4 py-4">
                <DescList
                  items={[
                    { label: "地址池", value: pool.cidr + "（" + pool.name + "）" },
                    { label: "总地址", value: String(pool.total) },
                    { label: "已分配", value: String(pool.used) },
                    { label: "可用", value: String(pool.available) },
                    {
                      label: "使用率",
                      value:
                        Math.round(pool.usage_ratio * 100) + "%" +
                        (pool.usage_ratio > 0.85 ? "（偏高，请扩容）" : ""),
                    },
                  ]}
                />
              </div>
            ) : (
              <div className="px-4 py-4 text-sm text-ink-2">地址池信息不可用（未初始化或读取失败）。</div>
            )}
          </Card>
          <Card>
            <CardHeader
              title="NAT 与实际状态"
              desc="期望配置与实际生效状态的对照"
              extra={
                <Button size="sm" icon={<Network size={14} />} onClick={() => setApplyOpen(true)}>
                  应用到设备
                </Button>
              }
            />
            <div className="px-4 py-4">
              <DescList
                items={[
                  {
                    label: "期望 NAT",
                    value: defaults.nat_enabled ? "启用（" + defaults.nat_chain + "）" : "未启用",
                  },
                  {
                    label: "期望转发",
                    value: defaults.forward_enabled ? "启用" : "未启用",
                  },
                  {
                    label: "实际 NAT",
                    value: nat ? (nat.enabled ? "启用（" + nat.chain + "）" : "未启用") : "未知",
                  },
                  {
                    label: "实际转发",
                    value: nat ? (nat.forward_enabled ? "启用" : "未启用") : "未知",
                  },
                ]}
              />
              <Banner tone="neutral" className="mt-4">
                应用操作会创建后台任务，将当前默认值下发到所选设备的 CCD；不直接修改服务器系统配置。
              </Banner>
            </div>
          </Card>
        </div>
      </div>
      <ConfirmDialog
        open={applyOpen}
        spec={{
          title: "应用网络默认值",
          target: "所有已签发设备（空列表 = 全部）",
          impact: [
            "为设备重写 CCD 路由/DNS 推送。",
            "在线设备在下次连接后生效。",
          ],
          interruption: "任务执行期间设备配置短暂不可用。",
          confirmLabel: "创建应用任务",
        }}
        onCancel={() => setApplyOpen(false)}
        onConfirm={() => void doApply()}
        busy={busy}
      />
    </div>
  );
}

/* ---------------- 服务配置 ---------------- */
const serviceFields: {
  key: string;
  label: string;
  kind: "select" | "number" | "text" | "bool";
  options?: string[];
  hint?: string;
  restart?: boolean;
}[] = [
  { key: "protocol", label: "监听协议", kind: "select", options: ["udp", "tcp"], restart: true },
  { key: "port", label: "监听端口", kind: "number", hint: "1–65535", restart: true },
  { key: "cipher", label: "加密套件", kind: "select", options: ["AES-256-GCM", "AES-128-GCM"], restart: true },
  { key: "topology", label: "拓扑", kind: "select", options: ["subnet", "net30", "p2p"], restart: true },
  { key: "keepalive", label: "Keepalive（如 10 60）", kind: "text", hint: "间隔与超时（秒）", restart: true },
  { key: "persist_key", label: "持久化本地端口", kind: "bool", restart: true },
  { key: "max_clients", label: "客户端上限", kind: "number", hint: "≥1", restart: true },
  { key: "log", label: "日志级别", kind: "select", options: ["level0", "level3", "level5"], restart: false },
  { key: "status", label: "状态版本", kind: "select", options: ["1", "3"], restart: false },
  { key: "duplicate_cn", label: "允许重复 CN", kind: "bool", restart: true },
];

function ServicePanel() {
  const { refresh } = useOps();
  const [revisions, setRevisions] = useState<ApiServerConfigRevision[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [preview, setPreview] = useState<{ revision_id: string; values: Record<string, unknown> } | null>(null);
  const [applyId, setApplyId] = useState("");
  const [confirmApply, setConfirmApply] = useState(false);
  const [confirmRollback, setConfirmRollback] = useState(false);

  const latest = revisions.find((r) => r.state === "applied") ?? revisions[0];

  const load = async () => {
    setLoading(true);
    setError("");
    try {
      const result = await listServerConfigRevisions();
      setRevisions(result.items);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "配置版本读取失败");
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const currentValues: Record<string, string> = {};
  const raw = (latest?.values ?? {}) as Record<string, unknown>;
  for (const f of serviceFields) {
    const v = raw[f.key];
    if (typeof v === "boolean") currentValues[f.key] = v ? "true" : "false";
    else if (v !== undefined && v !== null) currentValues[f.key] = String(v);
  }

  const edit = (key: string, value: string) => setValues((prev) => ({ ...prev, [key]: value }));

  const toTyped = (map: Record<string, string>): Record<string, unknown> => {
    const out: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(map)) {
      const field = serviceFields.find((f) => f.key === k);
      if (!field) continue;
      if (field.kind === "number") out[k] = Number(v);
      else if (field.kind === "bool") out[k] = v === "true";
      else out[k] = v;
    }
    return out;
  };

  const doPreview = async () => {
    setBusy(true);
    setError("");
    setPreview(null);
    try {
      const typed = toTyped({ ...currentValues, ...values });
      const result = await previewServerConfig(typed);
      setPreview({ revision_id: result.revision_id, values: typed });
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "配置预检失败");
    } finally {
      setBusy(false);
    }
  };

  const doApply = async (id: string) => {
    setBusy(true);
    setError("");
    try {
      await applyServerConfig(id);
      await refresh();
      setConfirmApply(false);
      setApplyId("");
      setPreview(null);
      setValues({});
      await load();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "应用任务创建失败");
    } finally {
      setBusy(false);
    }
  };

  const doRollback = async () => {
    setBusy(true);
    setError("");
    try {
      await rollbackServerConfig();
      await refresh();
      setConfirmRollback(false);
      await load();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "回滚任务创建失败");
    } finally {
      setBusy(false);
    }
  };

  const changedKeys = Object.keys(values).filter((k) => values[k] !== (currentValues[k] ?? ""));

  return (
    <div className="space-y-4">
      {error && <Banner tone="bad">{error}</Banner>}
      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader
            title="服务参数"
            desc="结构化编辑，不提供原始指令或路径输入；修改需预检后应用"
            extra={
              <Button
                size="sm"
                variant="primary"
                icon={<Server size={14} />}
                loading={busy}
                disabled={changedKeys.length === 0}
                onClick={() => void doPreview()}
              >
                预检并生成版本
              </Button>
            }
          />
          <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
            {serviceFields.map((f) => (
              <Field key={f.key} label={f.label} hint={f.hint}>
                {f.kind === "select" || f.kind === "bool" ? (
                  <Select
                    value={values[f.key] ?? currentValues[f.key] ?? ""}
                    onChange={(e) => edit(f.key, e.target.value)}
                  >
                    <option value="">未设置</option>
                    {f.kind === "bool" ? (
                      <>
                        <option value="true">开启</option>
                        <option value="false">关闭</option>
                      </>
                    ) : (
                      f.options?.map((o) => (
                        <option key={o} value={o}>
                          {o}
                        </option>
                      ))
                    )}
                  </Select>
                ) : (
                  <Input
                    value={values[f.key] ?? currentValues[f.key] ?? ""}
                    onChange={(e) => edit(f.key, e.target.value)}
                  />
                )}
              </Field>
            ))}
          </div>
          {changedKeys.length > 0 && (
            <div className="border-t border-line px-4 py-3 text-sm text-ink-2">
              已修改 {changedKeys.length} 项：{changedKeys.join("、")}
            </div>
          )}
          {preview && (
            <div className="border-t border-line px-4 py-3">
              <Banner tone="ok" title="预检通过，已生成配置版本">
                新版本已登记（草稿），确认后将创建应用任务。
                {serviceFields.some((f) => f.restart && changedKeys.includes(f.key))
                  ? "本次修改包含需要重启服务的参数，应用后建议执行受控重启。"
                  : ""}
              </Banner>
              <div className="mt-3 flex gap-2">
                <Button variant="primary" size="sm" loading={busy} onClick={() => setConfirmApply(true)}>
                  确认应用
                </Button>
                <Button size="sm" onClick={() => setPreview(null)}>
                  放弃
                </Button>
              </div>
            </div>
          )}
        </Card>
        <Card>
          <CardHeader
            title="配置版本历史"
            extra={
              <Button
                size="sm"
                icon={<RotateCcw size={14} />}
                loading={busy}
                onClick={() => setConfirmRollback(true)}
              >
                回滚到上一版本
              </Button>
            }
          />
          <DataTable
            rows={revisions}
            rowKey={(r) => r.id}
            state={loading ? "loading" : "ready"}
            onRetry={() => void load()}
            pageSize={8}
            columns={[
              {
                key: "version",
                title: "版本",
                sortValue: (r) => r.version,
                render: (r) => "v" + r.version,
              },
              {
                key: "state",
                title: "状态",
                render: (r) => (
                  <Tag tone={r.state === "applied" ? "ok" : r.state === "draft" ? "brand" : "neutral"}>
                    {r.state === "applied" ? "已应用" : r.state === "draft" ? "草稿" : r.state}
                  </Tag>
                ),
              },
              {
                key: "at",
                title: "创建时间",
                sortValue: (r) => r.created_at,
                render: (r) => fmtDateTime(r.created_at),
              },
              {
                key: "applied",
                title: "应用时间",
                render: (r) => (r.applied_at ? fmtDateTime(r.applied_at) : "—"),
              },
              {
                key: "actions",
                title: "操作",
                render: (r) =>
                  r.state === "draft" ? (
                    <Button size="sm" onClick={() => setApplyId(r.id)}>
                      应用此版本
                    </Button>
                  ) : (
                    "—"
                  ),
              },
            ]}
          />
        </Card>
      </div>
      <ConfirmDialog
        open={confirmApply}
        spec={{
          title: "应用服务配置",
          target: "OpenVPN 服务参数（新版本）",
          impact: [
            "通过代理写入结构化配置并标记版本为已应用。",
            serviceFields.some((f) => f.restart && changedKeys.includes(f.key))
              ? "包含需重启参数：应用后需要受控重启才能生效。"
              : "无需重启即可生效。",
          ],
          interruption: "应用期间服务可能短暂中断。",
          confirmLabel: "创建应用任务",
        }}
        onCancel={() => setConfirmApply(false)}
        onConfirm={() => preview && void doApply(preview.revision_id)}
        busy={busy}
      />
      <ConfirmDialog
        open={confirmRollback}
        spec={{
          title: "回滚服务配置",
          target: "最近一次已应用版本",
          impact: ["重新应用上一个版本的参数。", "回滚同样记录审计。"],
          interruption: "回滚期间服务可能短暂中断。",
          confirmLabel: "创建回滚任务",
        }}
        onCancel={() => setConfirmRollback(false)}
        onConfirm={() => void doRollback()}
        busy={busy}
      />
      {applyId && !confirmApply && (
        <Modal
          open
          title="应用配置版本"
          onClose={() => setApplyId("")}
          footer={
            <>
              <Button onClick={() => setApplyId("")}>取消</Button>
              <Button variant="primary" loading={busy} onClick={() => void doApply(applyId)}>
                确认应用
              </Button>
            </>
          }
        >
          <Banner tone="warn">
            将应用所选配置版本（{applyId.slice(0, 8)}…）。请确认参数无误后继续。
          </Banner>
        </Modal>
      )}
    </div>
  );
}

export default function Configuration({ service }: { service: boolean }) {
  const [tab, setTab] = useState<"network" | "service">(service ? "service" : "network");
  return (
    <>
      <PageHeader
        title={service ? "服务配置" : "网络管理"}
        desc={
          service
            ? "OpenVPN 服务参数的版本化配置与变更流程"
            : "受管网络配置：地址池、路由、DNS、出口与 NAT 的期望配置与实际状态"
        }
      />
      <div className="mb-5 overflow-auto">
        <Tabs
          className="min-w-max"
          tabs={[
            { key: "network", label: "网络管理" },
            { key: "service", label: "服务配置" },
          ]}
          value={tab}
          onChange={setTab}
        />
      </div>
      {tab === "network" ? <NetworkPanel /> : <ServicePanel />}
    </>
  );
}
