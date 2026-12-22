import { useEffect, useState } from "react";
import { Network as NetworkIcon, Radar, Save } from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
  Checkbox,
  DescList,
  Field,
  FormActionBar,
  Input,
  PageHeader,
  Select,
} from "../../ds/primitives";
import { Banner } from "../../ds/feedback";
import { ConfirmDialog, useToast } from "../../ds/overlay";
import { Tag } from "../../ds/status";
import { useOps, useRefreshOnOpsComplete } from "../../state/ops";
import { useConfig } from "../ConfigStore";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import {
  getNetworkDefaults,
  saveNetworkDefaults,
  getPoolUsage,
  getNatStatus,
  probeHostNat,
  applyHostNat,
  applyNetworkDefaults,
  discoverNetwork,
  runNetworkDiscover,
} from "../../api/admin";
import type { ApiNetworkDefaults, ApiPoolUsage, ApiHostProbeResult } from "../../api/types";
import type { ApiNatStatus } from "../../api/admin";

const blankDefaults = (): ApiNetworkDefaults => ({
  mode: "full_tunnel",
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
    mode: raw.mode === "split_tunnel" ? "split_tunnel" : "full_tunnel",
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

export default function Network() {
  const { refresh } = useOps();
  const { refreshDefaults, defaultsError } = useConfig();
  const toast = useToast();
  const [defaults, setDefaults] = useState<ApiNetworkDefaults>(blankDefaults());
  const [savedDefaults, setSavedDefaults] = useState<ApiNetworkDefaults>(blankDefaults());
  const [loading, setLoading] = useState(true);
  const [pool, setPool] = useState<ApiPoolUsage | null>(null);
  const [nat, setNat] = useState<ApiNatStatus["nat"] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [applyOpen, setApplyOpen] = useState(false);
  const [probe, setProbe] = useState<ApiHostProbeResult | null>(null);
  const [probeBusy, setProbeBusy] = useState(false);
  const [probeError, setProbeError] = useState("");
  const [natBusy, setNatBusy] = useState(false);
  const [natError, setNatError] = useState("");
  const [natApplyOpen, setNatApplyOpen] = useState(false);

  const load = async () => {
    setLoading(true);
    setError("");
    try {
      const [defaultsResult, poolResult, natResult] = await Promise.all([
        getNetworkDefaults(),
        getPoolUsage().catch((cause) => {
          setError(requestFailureMessage(cause, "地址池状态读取失败"));
          return null;
        }),
        getNatStatus().catch((cause) => {
          setError(requestFailureMessage(cause, "宿主 NAT 状态读取失败"));
          return null;
        }),
      ]);
      const normalized = normalizeDefaults(defaultsResult?.defaults);
      setDefaults(normalized);
      setSavedDefaults(normalized);
      setPool(poolResult?.pool ?? null);
      setNat(natResult?.nat ?? null);
    } catch (cause) {
      setError(requestFailureMessage(cause, "网络配置读取失败"));
    } finally {
      setLoading(false);
    }
  };
  useRefreshOnOpsComplete(() => load());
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
      await refreshDefaults();
      toast({
        tone: "ok",
        title: "网络默认值已保存",
        desc: "已签发证书的路由策略在签发时已冻结为快照，不会随本次修改回写；新签发设备将使用新默认值。",
      });
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "网络默认值保存失败"));
    } finally {
      setBusy(false);
    }
  };

  const changed = JSON.stringify(defaults) !== JSON.stringify(savedDefaults);
  const reset = () => {
    setDefaults(savedDefaults);
    setError("");
  };

  const doApply = async () => {
    setBusy(true);
    setError("");
    try {
      await applyNetworkDefaults([]);
      await refresh();
      setApplyOpen(false);
    } catch (cause) {
      setError(requestFailureMessage(cause, "网络应用任务创建失败"));
    } finally {
      setBusy(false);
    }
  };

  const doProbeNat = async () => {
    setNatBusy(true);
    setNatError("");
    try {
      const result = await probeHostNat();
      if (result?.nat) {
        setNat((prev) => (prev ? { ...prev, actual: result.nat } : prev));
      }
      await load();
    } catch (cause) {
      setNatError(requestFailureMessage(cause, "宿主 NAT 状态探测失败"));
    } finally {
      setNatBusy(false);
    }
  };

  const doApplyNatHost = async () => {
    setNatBusy(true);
    setNatError("");
    try {
      await applyHostNat();
      await refresh();
      setNatApplyOpen(false);
      await load();
    } catch (cause) {
      setNatError(requestFailureMessage(cause, "宿主 NAT 应用任务创建失败"));
    } finally {
      setNatBusy(false);
    }
  };

  const loadProbe = async () => {
    try {
      const result = await discoverNetwork();
      setProbe(result?.probe ?? null);
    } catch (cause) {
      setProbe(null);
      setProbeError(requestFailureMessage(cause, "历史网络探测结果读取失败"));
    }
  };

  const runProbe = async () => {
    setProbeBusy(true);
    setProbeError("");
    try {
      const result = await runNetworkDiscover();
      setProbe(result?.probe ?? null);
    } catch (cause) {
      setProbeError(requestFailureMessage(cause, "宿主网络探测执行失败"));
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
      <PageHeader
        title="网络管理"
        desc="受管网络配置：地址池、路由、DNS、出口与 NAT 的期望配置与实际状态"
      />
      {error && <Banner tone="bad">{error}</Banner>}
      {!error && defaultsError && <Banner tone="bad">{defaultsError}</Banner>}
      <div className="grid gap-4 lg:grid-cols-3">
        <Card className="lg:col-span-2">
          <CardHeader
            title="默认路由与 DNS"
            desc="签发时“继承服务端默认”的来源；修改默认值不会回写已签发证书。"
          />
          <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
            <Field label="默认路由模式" hint="全流量模式会下发 redirect-gateway，指定网段模式只推送下方业务网段">
              <Select
                value={defaults.mode}
                onChange={(e) =>
                  setDefaults({
                    ...defaults,
                    mode: e.target.value === "split_tunnel" ? "split_tunnel" : "full_tunnel",
                    route_cidrs: e.target.value === "full_tunnel" ? [] : defaults.route_cidrs,
                  })
                }
              >
                <option value="full_tunnel">转发全部 IPv4 流量</option>
                <option value="split_tunnel">仅转发指定网段</option>
              </Select>
            </Field>
            <Field
              label="默认推送路由（IPv4 CIDR，每行一个）"
              hint={defaults.mode === "full_tunnel" ? "全流量模式下无需配置，保存时会自动清空" : "仅转发指定网段模式下生效"}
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
              hint="留空表示不限制；配置后证书级策略只允许选择此范围内的网段"
            >
              <textarea
                className="min-h-24 w-full rounded-md border border-line-strong bg-surface px-2.5 py-2 font-mono text-sm outline-none focus:border-brand focus:ring-2 focus:ring-brand/15"
                value={defaults.allowed_routes.join("\n")}
                onChange={(e) => setDefaults({ ...defaults, allowed_routes: cidrList(e.target.value) })}
              />
            </Field>
            <Field label="批准 DNS 范围（每行一个）" hint="留空表示不限制；配置后严格校验 DNS 是否在此范围内">
              <textarea
                className="min-h-16 w-full rounded-md border border-line-strong bg-surface px-2.5 py-2 font-mono text-sm outline-none focus:border-brand focus:ring-2 focus:ring-brand/15"
                value={defaults.allowed_dns.join("\n")}
                onChange={(e) => setDefaults({ ...defaults, allowed_dns: cidrList(e.target.value) })}
              />
            </Field>
          </div>
        </Card>
        <Card className="self-start lg:col-span-1">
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
                <div className="grid gap-3">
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
      </div>
      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader
            title="NAT 与转发"
            desc="期望配置与实际生效状态的对照"
            extra={
              <div className="flex flex-wrap gap-2">
                <Button size="sm" icon={<Radar size={14} />} disabled={natBusy} onClick={() => void doProbeNat()}>
                  {natBusy ? "检测中…" : "检测实际状态"}
                </Button>
                <Button size="sm" icon={<NetworkIcon size={14} />} disabled={natBusy} onClick={() => setNatApplyOpen(true)}>
                  应用到宿主机
                </Button>
                <Button size="sm" icon={<NetworkIcon size={14} />} onClick={() => setApplyOpen(true)}>
                  应用到设备
                </Button>
              </div>
            }
          />
          <div className="px-4 py-4">
            {natError && (
              <Banner tone="bad" className="mb-3">
                {natError}
              </Banner>
            )}
            <div className="mb-4 flex flex-wrap items-center gap-4">
              <Checkbox
                checked={defaults.nat_enabled}
                onChange={(v) => setDefaults({ ...defaults, nat_enabled: v })}
                label="启用 NAT（地址伪装）"
              />
              <Checkbox
                checked={defaults.forward_enabled}
                onChange={(v) => setDefaults({ ...defaults, forward_enabled: v })}
                label="启用内核转发"
              />
            </div>
            <Field label="NAT 规则链">
              <Input
                value={defaults.nat_chain}
                onChange={(e) => setDefaults({ ...defaults, nat_chain: e.target.value })}
              />
            </Field>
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
                  value: nat
                    ? nat.actual.stale
                      ? "未知（未探测）"
                      : nat.actual.exists
                        ? "启用（" + nat.actual.chain + "）"
                        : "未启用"
                    : "未知",
                },
                {
                  label: "实际转发",
                  value: nat && !nat.actual.stale ? (nat.actual.forward_enabled ? "启用" : "未启用") : "未知",
                },
                {
                  label: "探测时间",
                  value: nat && nat.actual.probed_at ? fmtDateTime(nat.actual.probed_at) : "—",
                },
              ]}
            />
            <Banner tone="neutral" className="mt-4">
              “应用到宿主机”会按当前默认值配置宿主机 iptables NAT 链（TunnelDeck 链跳转 + 按目的网段 MASQUERADE），并开启内核转发；“应用到设备”仅下发设备 CCD，不改宿主机防火墙。
            </Banner>
          </div>
        </Card>
        <Card>
          <CardHeader
            title="地址池用量"
            desc="实际占用来自数据库分配记录"
            extra={
              nat && (
                <Tag tone={nat.expected.enabled && nat.expected.forward_enabled ? "ok" : "warn"}>
                  {nat.expected.enabled && nat.expected.forward_enabled ? "NAT 已生效" : "NAT 未完全生效"}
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
      </div>
      <FormActionBar
        changed={changed}
        saving={busy}
        saveIcon={<Save size={14} />}
        saveLabel="保存默认值"
        onSave={() => void save()}
        onReset={reset}
        savedHint="当前为已保存的网络默认值。"
        dirtyHint="有未保存的更改，保存后新签发设备将使用新默认值。"
      />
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
      <ConfirmDialog
        open={natApplyOpen}
        spec={{
          title: "应用 NAT 到宿主机",
          target: "宿主机 iptables（nat 表）",
          impact: [
            "按当前默认值创建/更新 TunnelDeck NAT 链：来源为 VPN 地址池，按批准路由范围逐网段 MASQUERADE。",
            "需要时开启内核转发（ip_forward=1）。",
            "仅修改 TunnelDeck 专属链与跳转规则，不影响其他防火墙规则。",
          ],
          interruption: "任务执行期间宿主机 NAT 规则短暂变更。",
          confirmLabel: "创建应用任务",
        }}
        onCancel={() => setNatApplyOpen(false)}
        onConfirm={() => void doApplyNatHost()}
        busy={natBusy}
      />
    </div>
  );
}
