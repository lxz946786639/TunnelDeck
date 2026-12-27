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
import { Tag, type Tone } from "../../ds/status";
import { useOps, useRefreshOnOpsComplete, type Operation } from "../../state/ops";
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
  runNetworkDiscover,
} from "../../api/admin";
import type { ApiNetworkDefaults, ApiPoolUsage } from "../../api/types";
import type { ApiNatStatus } from "../../api/admin";

const blankDefaults = (): ApiNetworkDefaults => ({
  mode: "full_tunnel",
  dns_servers: [],
  allowed_routes: [],
  default_routes: [],
  allowed_dns: [],
  nat_enabled: false,
  nat_chain: "TunnelDeck",
  forward_enabled: false,
});

// 与后端 hostnat.ValidateChainName 保持一致的链名校验规则。
const DEFAULT_NAT_CHAIN = "TunnelDeck";
const NAT_CHAIN_PATTERN = /^[A-Za-z0-9_-]{1,28}$/;
const RESERVED_NAT_CHAINS = new Set([
  "PREROUTING",
  "INPUT",
  "FORWARD",
  "OUTPUT",
  "POSTROUTING",
  "DOCKER",
  "DOCKER-USER",
  "DOCKER-ISOLATION-STAGE-1",
  "DOCKER-ISOLATION-STAGE-2",
  "DOCKER-BRIDGE",
  "DOCKER-INTERNAL",
  "DOCKER-FORWARD",
  "DOCKER-HA-PREROUTING",
  "DOCKER-HA-INPUT",
  "DOCKER-HA-OUTPUT",
]);

function natChainError(value: string): string {
  const chain = value.trim();
  if (!chain) return "";
  if (!NAT_CHAIN_PATTERN.test(chain)) {
    return "只允许字母、数字、下划线和连字符，长度 1-28 位。";
  }
  if (RESERVED_NAT_CHAINS.has(chain.toUpperCase())) {
    return "该名称是 iptables 内建链或 Docker 占用链，应用时会清空并删除它，破坏宿主防火墙规则，请换一个名称。";
  }
  return "";
}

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
    dns_servers: stringList(raw.dns_servers),
    allowed_routes: stringList(raw.allowed_routes),
    default_routes: stringList(raw.default_routes),
    allowed_dns: stringList(raw.allowed_dns),
    nat_enabled: typeof raw.nat_enabled === "boolean" ? raw.nat_enabled : base.nat_enabled,
    nat_chain:
      typeof raw.nat_chain === "string" && raw.nat_chain.trim() ? raw.nat_chain : base.nat_chain,
    forward_enabled:
      typeof raw.forward_enabled === "boolean" ? raw.forward_enabled : base.forward_enabled,
    updated_at: typeof raw.updated_at === "string" ? raw.updated_at : undefined,
  };
}

function cidrList(value: string): string[] {
  return value
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

const OP_RUNNING: string[] = ["queued", "running", "rollback_running"];
const OP_FAILED: string[] = ["failed", "partially_failed", "manual_recovery_required"];

type ApplyState = { tone: Tone; text: string; detail?: string };

// 把一次“应用任务”的常见状态映射为展示节点；任务成功时返回 null，
// 由调用方结合实际生效状态与期望配置做最终判定。
function applyTaskState(op: Operation | null): ApplyState | null {
  if (!op) return { tone: "unk", text: "尚无应用记录" };
  const at = op.updatedAt ? fmtDateTime(op.updatedAt) : undefined;
  if (OP_RUNNING.includes(op.status)) return { tone: "brand", text: "任务执行中…", detail: at };
  if (OP_FAILED.includes(op.status)) {
    return { tone: "bad", text: "上次应用失败", detail: op.error_message?.slice(0, 120) || at };
  }
  if (op.status === "rolled_back") return { tone: "unk", text: "上次任务已回滚", detail: at };
  if (op.status === "cancelled") return { tone: "unk", text: "上次任务已取消", detail: at };
  return null;
}

function ApplyStatusView({ state }: { state: ApplyState }) {
  return (
    <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
      <Tag tone={state.tone}>{state.text}</Tag>
      {state.detail && <span className="text-xs text-ink-3">{state.detail}</span>}
    </span>
  );
}

export default function Network() {
  const { refresh, ops = [] } = useOps();
  const {
    refreshDefaults,
    defaultsError,
    serverRoutes,
    serverRoutesLoading,
    serverRoutesError,
    refreshServerRoutes,
  } = useConfig();
  const toast = useToast();
  const [defaults, setDefaults] = useState<ApiNetworkDefaults>(blankDefaults());
  const [savedDefaults, setSavedDefaults] = useState<ApiNetworkDefaults>(blankDefaults());
  // 两个 DNS 文本域以“草稿文本”为显示源：文本保留用户输入的换行与空白，同时
  // 解析进 defaults 列表用于脏检查与保存。此前受控值直接 join 列表，行尾回车
  // 会被解析-回写立刻过滤掉，导致无法换行追加新条目。
  const [dnsText, setDnsText] = useState("");
  const [allowedDnsText, setAllowedDnsText] = useState("");
  const [loading, setLoading] = useState(true);
  const [pool, setPool] = useState<ApiPoolUsage | null>(null);
  const [nat, setNat] = useState<ApiNatStatus["nat"] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [applyOpen, setApplyOpen] = useState(false);
  const [dnsBusy, setDnsBusy] = useState(false);
  const [dnsError, setDnsError] = useState("");
  const [natBusy, setNatBusy] = useState(false);
  const [natError, setNatError] = useState("");
  const [natApplyOpen, setNatApplyOpen] = useState(false);
  const [guardAction, setGuardAction] = useState<"probe" | "host" | "cert" | null>(null);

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
      setDnsText(normalized.dns_servers.join("\n"));
      setAllowedDnsText(normalized.allowed_dns.join("\n"));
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
    // 进入页面时同步最新路由表，避免其它端或自动发现造成的路由变更不显示。
    void refreshServerRoutes();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const save = async (): Promise<boolean> => {
    const chainIssue = natChainError(defaults.nat_chain);
    if (chainIssue) {
      setError(`NAT 规则链不合法：${chainIssue}`);
      return false;
    }
    setBusy(true);
    setError("");
    try {
      // 批准范围只保留路由表中仍存在的网段，避免残留已删除的手填旧值。
      const payload: ApiNetworkDefaults = {
        ...defaults,
        // 链名留空时回退为默认值，与后端保存逻辑一致。
        nat_chain: defaults.nat_chain.trim() || DEFAULT_NAT_CHAIN,
        allowed_routes: defaults.allowed_routes.filter((cidr) =>
          serverRoutes.some((route) => route.cidr === cidr),
        ),
        // 默认推送网段只保留批准范围内且仍在路由表中的项；full_tunnel 不下发。
        default_routes:
          defaults.mode === "split_tunnel"
            ? defaults.default_routes.filter(
                (cidr) =>
                  defaults.allowed_routes.includes(cidr) &&
                  serverRoutes.some((route) => route.cidr === cidr),
              )
            : [],
      };
      await saveNetworkDefaults(payload);
      await refreshDefaults();
      toast({
        tone: "ok",
        title: "网络默认值已保存",
        desc: "已签发证书的路由策略在签发时已冻结为快照，不会随本次修改回写；新签发证书将使用新默认值。",
      });
      await load();
      return true;
    } catch (cause) {
      setError(requestFailureMessage(cause, "网络默认值保存失败"));
      return false;
    } finally {
      setBusy(false);
    }
  };

  const changed = JSON.stringify(defaults) !== JSON.stringify(savedDefaults);
  const natChainIssue = natChainError(defaults.nat_chain);
  const reset = () => {
    setDefaults(savedDefaults);
    setDnsText(savedDefaults.dns_servers.join("\n"));
    setAllowedDnsText(savedDefaults.allowed_dns.join("\n"));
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

  const fillDnsFromProbe = async () => {
    setDnsBusy(true);
    setDnsError("");
    try {
      const result = await runNetworkDiscover();
      const dns = result?.probe?.dns ?? [];
      if (!dns.length) {
        setDnsError("未采集到 DNS，请检查宿主网络后重试。");
        return;
      }
      const merged = [...defaults.dns_servers];
      for (const item of dns) {
        if (item && !merged.includes(item)) merged.push(item);
      }
      setDefaults({ ...defaults, dns_servers: merged });
      setDnsText(merged.join("\n"));
      toast({
        tone: "ok",
        title: "DNS 已获取",
        desc: "已把采集到的 DNS 填入默认 DNS，保存默认值后生效。",
      });
    } catch (cause) {
      setDnsError(requestFailureMessage(cause, "宿主网络探测执行失败"));
    } finally {
      setDnsBusy(false);
    }
  };

  // ---- NAT / 转发健康判定 ----
  // 以“已保存的默认值”为期望基准：勾了但没保存的修改由底部操作栏提示，
  // 这里回答的是“当前生效配置是否健康”。
  const expectedChain = savedDefaults.nat_chain.trim() || "TunnelDeck";
  const probed = nat != null && !nat.actual.stale;
  const natIssues: { tone: "bad" | "unk"; text: string }[] = [];
  if (!savedDefaults.nat_enabled) {
    natIssues.push({
      tone: "bad",
      text: "NAT 未启用：客户端流量不做地址伪装，回包无法路由回 VPN 地址池，除与服务器同网段的地址外，批准内网网段与互联网均不可达。",
    });
  }
  if (!savedDefaults.forward_enabled) {
    natIssues.push({
      tone: "bad",
      text: "内核转发未启用：宿主机不会在 tun 与物理网卡之间转发数据包，客户端无法访问任何非本机网段。",
    });
  }
  if (probed && savedDefaults.nat_enabled && nat) {
    if (!nat.actual.exists) {
      natIssues.push({
        tone: "bad",
        text: "期望启用 NAT，但宿主机上规则未生效：客户端能连上 VPN 但流量无法出网，请点击「应用到宿主机」。",
      });
    } else if (nat.actual.chain !== expectedChain) {
      natIssues.push({
        tone: "bad",
        text: `宿主机生效的规则链为 ${nat.actual.chain}，与期望的 ${expectedChain} 不一致：配置修改后尚未重新下发，请点击「应用到宿主机」。`,
      });
    }
  }
  if (probed && savedDefaults.forward_enabled && nat && !nat.actual.forward_enabled) {
    natIssues.push({
      tone: "bad",
      text: "期望启用内核转发，但宿主机 ip_forward 未开启：数据包不会被转发，客户端无法访问内网网段。",
    });
  }
  if (!probed) {
    natIssues.push({
      tone: "unk",
      text: "宿主实际状态未知（未探测或探测已过期）：无法确认 NAT 与内核转发是否生效，请点击「检测实际状态」。",
    });
  }
  const healthTone: "ok" | "bad" | "unk" = natIssues.some((issue) => issue.tone === "bad")
    ? "bad"
    : natIssues.length
      ? "unk"
      : "ok";

  // ---- 宿主机 / 证书的应用状态 ----
  // ops 由服务端按创建时间倒序返回，取第一条命中即最近一次任务。
  const natApplyOp = ops.find((op) => op.type === "network_nat_apply") ?? null;
  const certApplyOp = ops.find((op) => op.type === "network_apply") ?? null;
  const hostConsistent =
    probed &&
    nat != null &&
    (!savedDefaults.nat_enabled || (nat.actual.exists && nat.actual.chain === expectedChain)) &&
    (!savedDefaults.forward_enabled || nat.actual.forward_enabled);
  const natAt = natApplyOp?.updatedAt ? fmtDateTime(natApplyOp.updatedAt) : undefined;
  const hostStatus: ApplyState = (() => {
    const base = applyTaskState(natApplyOp);
    if (base) return base;
    if (!probed) return { tone: "unk", text: "已应用，实际状态待探测", detail: natAt };
    return hostConsistent
      ? { tone: "ok", text: "宿主机已与配置同步", detail: natAt }
      : { tone: "warn", text: "宿主机与配置不一致，请重新应用", detail: natAt };
  })();
  const certAt = certApplyOp?.updatedAt ? fmtDateTime(certApplyOp.updatedAt) : undefined;
  const certDefaultsNewer =
    certApplyOp?.status === "succeeded" &&
    !!savedDefaults.updated_at &&
    Date.parse(savedDefaults.updated_at) > Date.parse(certApplyOp.updatedAt);
  const certStatus: ApplyState = (() => {
    const base = applyTaskState(certApplyOp);
    if (base) return base;
    return certDefaultsNewer
      ? { tone: "warn", text: "已应用，之后默认值有更新未重新应用", detail: certAt }
      : { tone: "ok", text: "已应用", detail: certAt };
  })();

  return (
    <div className="space-y-4">
      <PageHeader
        title="网络管理"
        desc="受管网络配置：地址池、路由、DNS、出口与 NAT 的期望配置与实际状态"
      />
      {error && <Banner tone="bad">{error}</Banner>}
      {!error && defaultsError && <Banner tone="bad">{defaultsError}</Banner>}
      <div>
        <Card>
          <CardHeader
            title="默认路由与 DNS"
            desc="签发时“继承服务端默认”的来源；修改默认值不会回写已签发证书。"
          />
          <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
            <div className="flex min-w-0 flex-col gap-4">
              <Field
                label="默认路由模式"
                hint="全流量模式会下发 redirect-gateway，指定网段模式只推送下方业务网段"
              >
                <Select
                  value={defaults.mode}
                  onChange={(e) => {
                    const nextMode =
                      e.target.value === "split_tunnel" ? "split_tunnel" : "full_tunnel";
                    setDefaults({
                      ...defaults,
                      mode: nextMode,
                      // full_tunnel 不下发指定网段；切回 split_tunnel 时由管理员重新勾选。
                      default_routes: nextMode === "split_tunnel" ? defaults.default_routes : [],
                    });
                  }}
                >
                  <option value="full_tunnel">转发全部 IPv4 流量</option>
                  <option value="split_tunnel">仅转发指定网段</option>
                </Select>
              </Field>
              <Field
                label="批准路由范围"
                hint="批准范围来自“服务配置 → 路由信息”；勾选的网段将作为批准范围保存，配置后证书级策略只允许选择此范围内的网段"
              >
                <div className="flex max-h-48 flex-col gap-1.5 overflow-auto rounded-md border border-line-strong bg-surface px-2.5 py-2">
                  {serverRoutesLoading ? (
                    <div className="text-sm text-ink-2">路由信息读取中…</div>
                  ) : serverRoutesError ? (
                    <div className="flex flex-wrap items-center gap-2 text-sm text-bad">
                      <span>{serverRoutesError}</span>
                      <Button size="sm" variant="ghost" onClick={() => void refreshServerRoutes()}>
                        重试
                      </Button>
                    </div>
                  ) : serverRoutes.length === 0 ? (
                    <div className="text-sm text-ink-2">
                      路由表为空，请先到“服务配置”页的路由信息中添加或导入路由。
                    </div>
                  ) : (
                    serverRoutes.map((route) => {
                      const cidr = route.cidr;
                      const checked = defaults.allowed_routes.includes(cidr);
                      return (
                        <Checkbox
                          key={route.id}
                          checked={checked}
                          onChange={(v) =>
                            setDefaults({
                              ...defaults,
                              allowed_routes: checked
                                ? defaults.allowed_routes.filter((item) => item !== cidr)
                                : [...defaults.allowed_routes, cidr],
                            })
                          }
                          label={<span className="font-mono text-sm">{cidr}</span>}
                        />
                      );
                    })
                  )}
                </div>
              </Field>
              {defaults.mode === "split_tunnel" && (
                <Field
                  label="默认推送网段"
                  hint="仅转发指定网段模式下，签发时默认推送给客户端的网段；从批准范围内勾选，未勾选的网段不会随默认值下发"
                >
                  <div className="flex max-h-48 flex-col gap-1.5 overflow-auto rounded-md border border-line-strong bg-surface px-2.5 py-2">
                    {serverRoutesLoading ? (
                      <div className="text-sm text-ink-2">路由信息读取中…</div>
                    ) : serverRoutesError ? (
                      <div className="flex flex-wrap items-center gap-2 text-sm text-bad">
                        <span>{serverRoutesError}</span>
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => void refreshServerRoutes()}
                        >
                          重试
                        </Button>
                      </div>
                    ) : (
                      (() => {
                        const candidates = serverRoutes.filter((route) =>
                          defaults.allowed_routes.includes(route.cidr),
                        );
                        if (candidates.length === 0) {
                          return (
                            <div className="text-sm text-ink-2">
                              批准范围为空，请先勾选批准路由范围后再选择默认推送网段。
                            </div>
                          );
                        }
                        return candidates.map((route) => {
                          const cidr = route.cidr;
                          const checked = defaults.default_routes.includes(cidr);
                          return (
                            <Checkbox
                              key={route.id}
                              checked={checked}
                              onChange={(v) =>
                                setDefaults({
                                  ...defaults,
                                  default_routes: checked
                                    ? defaults.default_routes.filter((item) => item !== cidr)
                                    : [...defaults.default_routes, cidr],
                                })
                              }
                              label={<span className="font-mono text-sm">{cidr}</span>}
                            />
                          );
                        });
                      })()
                    )}
                  </div>
                </Field>
              )}
            </div>
            <div className="flex min-w-0 flex-col gap-4">
              <Field label="默认 DNS（每行一个）">
                <textarea
                  aria-label="默认 DNS（每行一个）"
                  className="min-h-16 w-full rounded-md border border-line-strong bg-surface px-2.5 py-2 font-mono text-sm outline-none focus:border-brand focus:ring-2 focus:ring-brand/15"
                  value={dnsText}
                  onChange={(e) => {
                    setDnsText(e.target.value);
                    setDefaults((current) => ({
                      ...current,
                      dns_servers: cidrList(e.target.value),
                    }));
                  }}
                />
                <div className="mt-1">
                  <Button
                    size="sm"
                    icon={<Radar size={14} />}
                    loading={dnsBusy}
                    onClick={() => void fillDnsFromProbe()}
                  >
                    自动获取并填入DNS
                  </Button>
                  {dnsError && <p className="mt-1 text-xs text-bad">{dnsError}</p>}
                </div>
              </Field>
              <Field
                label="批准 DNS 范围（每行一个）"
                hint="留空表示不限制；配置后严格校验 DNS 是否在此范围内"
              >
                <textarea
                  aria-label="批准 DNS 范围（每行一个）"
                  className="min-h-16 w-full rounded-md border border-line-strong bg-surface px-2.5 py-2 font-mono text-sm outline-none focus:border-brand focus:ring-2 focus:ring-brand/15"
                  value={allowedDnsText}
                  onChange={(e) => {
                    setAllowedDnsText(e.target.value);
                    setDefaults((current) => ({
                      ...current,
                      allowed_dns: cidrList(e.target.value),
                    }));
                  }}
                />
              </Field>
            </div>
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
                <Button
                  size="sm"
                  icon={<Radar size={14} />}
                  disabled={natBusy}
                  onClick={() => {
                    if (changed) {
                      setGuardAction("probe");
                      return;
                    }
                    void doProbeNat();
                  }}
                >
                  {natBusy ? "检测中…" : "检测实际状态"}
                </Button>
                <Button
                  size="sm"
                  icon={<NetworkIcon size={14} />}
                  disabled={natBusy}
                  onClick={() => {
                    if (changed) {
                      setGuardAction("host");
                      return;
                    }
                    setNatApplyOpen(true);
                  }}
                >
                  应用到宿主机
                </Button>
                <Button
                  size="sm"
                  icon={<NetworkIcon size={14} />}
                  onClick={() => {
                    if (changed) {
                      setGuardAction("cert");
                      return;
                    }
                    setApplyOpen(true);
                  }}
                >
                  应用到证书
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
            {!natError &&
              (healthTone === "ok" ? (
                <Banner tone="ok" className="mb-3">
                  NAT 与内核转发均已在宿主机生效，VPN 客户端可正常访问批准网段与出口流量。
                </Banner>
              ) : (
                <Banner
                  tone={healthTone === "bad" ? "bad" : "warn"}
                  title={
                    healthTone === "bad"
                      ? "NAT / 内核转发异常，客户端可能无法访问网络"
                      : "宿主实际状态待确认"
                  }
                  className="mb-3"
                >
                  <ul className="list-disc space-y-0.5 pl-4">
                    {natIssues.map((issue, index) => (
                      <li key={index}>{issue.text}</li>
                    ))}
                  </ul>
                </Banner>
              ))}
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
            <Field label="NAT 规则链" error={natChainIssue || null}>
              <Input
                value={defaults.nat_chain}
                onChange={(e) => setDefaults({ ...defaults, nat_chain: e.target.value })}
                invalid={Boolean(natChainIssue)}
              />
              {!natChainIssue && (
                <Banner tone="info" className="mt-2 mb-4">
                  {`留空保存时自动使用默认链 ${DEFAULT_NAT_CHAIN}。仅允许字母、数字、下划线和连字符（最长 28 位）。不要填写 PREROUTING、POSTROUTING 等 iptables 内建链，或 DOCKER、DOCKER-USER 等宿主已占用链名：应用到宿主机时会清空并删除该链，填写已有链名会破坏宿主防火墙规则。`}
                </Banner>
              )}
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
                  value:
                    nat && !nat.actual.stale
                      ? nat.actual.forward_enabled
                        ? "启用"
                        : "未启用"
                      : "未知",
                },
                {
                  label: "宿主应用状态",
                  value: <ApplyStatusView state={hostStatus} />,
                },
                {
                  label: "证书应用状态",
                  value: <ApplyStatusView state={certStatus} />,
                },
                {
                  label: "探测时间",
                  value: nat && nat.actual.probed_at ? fmtDateTime(nat.actual.probed_at) : "—",
                },
              ]}
            />
            <Banner tone="neutral" className="mt-4">
              “应用到宿主机”会按当前默认值配置宿主机 iptables NAT 链（TunnelDeck 链跳转 + 按目的网段
              MASQUERADE），并开启内核转发；“应用到证书”仅下发证书 CCD，不改宿主机防火墙。
            </Banner>
          </div>
        </Card>
        <Card>
          <CardHeader
            title="地址池用量"
            desc="固定 IP 分配记录 + 当前在线会话的动态占用"
            extra={
              nat && (
                <Tag tone={healthTone === "ok" ? "ok" : healthTone === "bad" ? "bad" : "unk"}>
                  {healthTone === "ok"
                    ? "NAT 已生效"
                    : healthTone === "bad"
                      ? "NAT 配置异常"
                      : "NAT 状态未知"}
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
                  { label: "固定分配", value: String(pool.fixed_used) },
                  { label: "在线动态", value: String(pool.dynamic_used) },
                  { label: "可用", value: String(pool.available) },
                  {
                    label: "使用率",
                    value:
                      Math.round(pool.usage_ratio * 100) +
                      "%" +
                      (pool.usage_ratio > 0.85 ? "（偏高，请扩容）" : ""),
                  },
                ]}
              />
            </div>
          ) : (
            <div className="px-4 py-4 text-sm text-ink-2">
              地址池信息不可用（未初始化或读取失败）。
            </div>
          )}
        </Card>
      </div>
      <FormActionBar
        changed={changed}
        saving={busy}
        saveDisabled={Boolean(natChainIssue)}
        saveIcon={<Save size={14} />}
        saveLabel="保存默认值"
        onSave={() => void save()}
        onReset={reset}
        savedHint="当前为已保存的网络默认值。"
        dirtyHint="有未保存的更改，保存后新签发证书将使用新默认值。"
      />
      <ConfirmDialog
        open={applyOpen}
        spec={{
          title: "应用网络默认值",
          target: "所有已签发证书（空列表 = 全部）",
          impact: ["为证书重写 CCD 路由/DNS 推送。", "在线证书在下次连接后生效。"],
          interruption: "任务执行期间证书配置短暂不可用。",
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
      <ConfirmDialog
        open={guardAction !== null}
        spec={{
          title: "存在未保存的修改",
          target:
            guardAction === "host"
              ? "「应用到宿主机」"
              : guardAction === "cert"
                ? "「应用到证书」"
                : "「检测实际状态」",
          impact: [
            "应用 / 检测使用服务端已保存的配置，并会刷新页面。",
            "未保存的修改将在刷新后丢失。",
          ],
          confirmLabel: "保存修改",
          ackLabel: "我已了解未保存的修改将丢失，先保存后再操作。",
        }}
        onCancel={() => setGuardAction(null)}
        onConfirm={() => {
          void save().then((ok) => {
            if (ok) setGuardAction(null);
          });
        }}
        busy={busy}
      />
    </div>
  );
}
