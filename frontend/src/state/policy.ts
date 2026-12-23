import type { Tone } from "../ds/status";
import type { ApiNetworkDefaults } from "../api/types";

// 证书级路由/DNS 策略。仅保存结构化字段，不生成或展示任何 OpenVPN 指令、CCD 原文。
// 模式与后端 domain.PolicyMode 对齐：full_tunnel / split_tunnel。
export type PolicyMode = "full_tunnel" | "split_tunnel";

export type Policy = {
  version: number;
  mode: PolicyMode;
  inherited: boolean;
  routes: string[];
  dns: string[];
  dnsInherited: boolean;
  dhcp: boolean;
  source: "服务端默认" | "管理员设置";
  by: string;
  at: string;
  reason: string;
  result: "已应用" | "应用失败，已回滚" | "需人工恢复" | "已签发，配置未就绪" | "已被替代";
  appliedAt?: string;
};
export type PolicyDraft = {
  mode: "inherit" | PolicyMode;
  routes: string[];
  dnsMode: "inherit" | "override";
  dns: string[];
  dhcp: boolean;
};
export type Defaults = { mode: PolicyMode; routes: string[]; dns: string[]; allowedRoutes: string[] } | null;
export type Resolved = Pick<
  Policy,
  "mode" | "inherited" | "routes" | "dns" | "dnsInherited" | "dhcp" | "source"
>;
export type Check = { name: string; tone: "ok" | "warn" | "bad"; text: string; to?: string };

// 用户申请网段与最终策略的覆盖核对。优先级与后端一致：
// invalid > uncovered > partial > covered。
export type RouteCoverageStatus = "covered" | "partial" | "uncovered" | "invalid";
export type RouteCoverageItem = { cidr: string; status: RouteCoverageStatus };
export type RouteCoverage = { status: RouteCoverageStatus; items: RouteCoverageItem[] };

export function compareRequestedRoutes(requestedCidrs: string[], policy: Resolved | null): RouteCoverage {
  const items: RouteCoverageItem[] = [];
  const requested = (requestedCidrs ?? []).map((v) => v.trim()).filter(Boolean);
  if (!policy) {
    return { status: "invalid", items: [] };
  }
  if (!requested.length) {
    return { status: "covered", items: [] };
  }
  const policyRoutes = (policy.mode === "split_tunnel" ? policy.routes : [])
    .map(parseCidr)
    .filter((r): r is NonNullable<typeof r> => !!r && r.len > 0)
    .map((r) => ({ start: r.start, end: r.end }))
    .sort((a, b) => a.start - b.start);
  const merged: typeof policyRoutes = [];
  for (const route of policyRoutes) {
    const last = merged[merged.length - 1];
    if (!last || route.start > last.end) merged.push({ ...route });
    else if (route.end > last.end) last.end = route.end;
  }
  for (const cidr of requested) {
    const target = parseCidr(cidr);
    let status: RouteCoverageStatus = "invalid";
    if (target && target.len > 0) {
      if (policy.mode === "full_tunnel") {
        status = "covered";
      } else {
        let covered = 0;
        for (const route of merged) {
          if (route.start <= target.start && target.end <= route.end) {
            status = "covered";
            break;
          }
          const start = Math.max(route.start, target.start);
          const end = Math.min(route.end, target.end);
          if (start < end) covered += end - start;
        }
        if (status !== "covered") {
          const size = target.end - target.start;
          status = covered === 0 ? "uncovered" : covered === size ? "covered" : "partial";
        }
      }
    }
    items.push({ cidr, status });
  }
  const status = items.some((i) => i.status === "invalid")
    ? "invalid"
    : items.some((i) => i.status === "uncovered")
      ? "uncovered"
      : items.some((i) => i.status === "partial")
        ? "partial"
        : "covered";
  return { status, items };
}

export const routeCoverageRequiresReview = (status: RouteCoverageStatus) =>
  status === "partial" || status === "uncovered" || status === "invalid";

export function routeCoverageMessages(coverage: RouteCoverage, policy: Resolved | null): string[] {
  const messages: string[] = [];
  if (coverage.status === "invalid") {
    messages.push("申请访问网段存在格式或范围错误，请修正后再提交");
    return messages;
  }
  if (policy?.mode === "full_tunnel") {
    messages.push("当前策略转发全部 IPv4 流量，申请网段已覆盖，无需重复添加");
  } else {
    const covered = coverage.items.filter((i) => i.status === "covered").map((i) => i.cidr);
    if (covered.length) messages.push(`当前策略已包含 ${covered.join("、")}，无需重复添加`);
  }
  if (routeCoverageRequiresReview(coverage.status)) {
    messages.push("当前策略未完全覆盖申请网段，提交后由管理员审批处理");
  }
  return messages;
}

export const modeTextOf = (mode: PolicyMode) =>
  mode === "full_tunnel" ? "转发全部 IPv4 流量" : "仅转发指定网段";

const octets = (s: string) => {
  const p = s.split(".");
  if (p.length !== 4 || p.some((x) => !/^(0|[1-9]\d{0,2})$/.test(x) || +x > 255)) return null;
  return p.reduce((a, b) => a * 256 + Number(b), 0);
};
const ip = (n: number) => [24, 16, 8, 0].map((s) => Math.floor(n / 2 ** s) % 256).join(".");
export function parseCidr(value: string) {
  const m = /^([\d.]+)\/(\d{1,2})$/.exec(value.trim());
  const start = m ? octets(m[1]) : null;
  if (!m || start === null || +m[2] > 32 || String(+m[2]) !== m[2]) return null;
  const len = +m[2],
    size = 2 ** (32 - len);
  return { start, end: start + size, len, aligned: start % size === 0, base: start - (start % size) };
}
const canonical = (v: string) => {
  const c = parseCidr(v);
  return c ? `${ip(c.start)}/${c.len}` : v.trim();
};
const overlaps = (x: string, y: string) => {
  const a = parseCidr(x),
    b = parseCidr(y);
  return !!a && !!b && a.start < b.end && b.start < a.end;
};

/** 每行一个错误信息（空字符串表示通过），用于表单就地提示。 */
export function routeErrors(list: string[], allowed: string[] = []) {
  return list.map((raw, i) => {
    const v = raw.trim(),
      c = parseCidr(v);
    if (!v) return "请填写网段或删除该行";
    if (!c) return "格式无效，应为 IPv4 CIDR，例如 198.51.100.0/26";
    if (c.len === 0) return "不能使用 0.0.0.0/0，请改选“转发全部 IPv4 流量”";
    if (!c.aligned) return `主机位非零，网络地址应为 ${ip(c.base)}/${c.len}`;
    const twin = list.slice(0, i).findIndex((x) => canonical(x) === canonical(v));
    if (twin >= 0) return `与第 ${twin + 1} 行重复`;
    const near = list.slice(0, i).findIndex((x) => overlaps(x, v));
    if (near >= 0) return `与第 ${near + 1} 行重叠，请合并为一个网段`;
    if (allowed.length && !allowed.some((a) => containsRoute(a, v)))
      return "不在服务端批准路由范围内";
    return "";
  });
}
function containsRoute(outer: string, inner: string) {
  const a = parseCidr(outer),
    b = parseCidr(inner);
  return !!a && !!b && a.start <= b.start && b.end <= a.end;
}

/** DNS 地址白名单校验：批准列表为空表示不限制；与后端 Normalize 语义一致。 */
export function dnsErrors(list: string[], allowed: string[] = []) {
  return list.map((raw) => {
    const v = raw.trim();
    if (!v) return "请填写 DNS 地址或删除该行";
    if (!ipv4(v)) return "格式无效，应为 IPv4 地址，例如 223.5.5.5";
    if (allowed.length && !allowed.some((a) => allowedDnsContains(a, v)))
      return "不在服务端批准 DNS 范围内";
    return "";
  });
}
const ipv4 = (v: string) => {
  const p = v.split(".");
  return p.length === 4 && p.every((x) => /^(0|[1-9]\d{0,2})$/.test(x) && +x <= 255);
};
/** 批准项可以是单个 IP（/32）或网段；空批准列表已由调用方放行。 */
function allowedDnsContains(allowedRaw: string, address: string) {
  const v = allowedRaw.trim();
  const slash = v.indexOf("/");
  if (slash < 0) return v === address;
  const cidr = parseCidr(v);
  const addrNum = octets(address);
  return !!cidr && addrNum !== null && addrNum >= cidr.start && addrNum < cidr.end;
}
/** 数值排序键：CIDR 用网络地址；纯 IPv4 地址按数值处理，解析失败返回 NaN。 */
const numericStart = (v: string) => {
  const c = parseCidr(v);
  if (c) return c.start;
  const n = octets(v);
  return n === null ? Number.NaN : n;
};
export const normalize = (list: string[]) => {
  const out: string[] = [];
  const seen = new Set<string>();
  for (const raw of list) {
    const v = canonical(raw);
    if (!seen.has(v)) {
      seen.add(v);
      out.push(v);
    }
  }
  return out.sort((a, b) => {
    const ka = numericStart(a),
      kb = numericStart(b);
    if (!Number.isNaN(ka) && !Number.isNaN(kb)) return ka - kb;
    if (Number.isNaN(ka)) return 1;
    if (Number.isNaN(kb)) return -1;
    return a.localeCompare(b);
  });
};

/** 由服务端网络默认值与权威路由表推导签发继承快照。route_cidrs 已退役，
 * 默认推送路由来自 server_routes 表（传入的 routeCidrs）。 */
export function defaultsFrom(
  defaults: ApiNetworkDefaults | null,
  routeCidrs?: string[],
): Defaults {
  if (!defaults) return null;
  const routes = routeCidrs ?? [];
  const dnsServers = Array.isArray(defaults.dns_servers) ? defaults.dns_servers : [];
  return {
    mode: defaults.mode === "split_tunnel" ? "split_tunnel" : "full_tunnel",
    // split_tunnel 时默认推送网段优先取 default_routes（批准范围的子集），
    // 未配置时回退为全部服务端路由。
    routes: defaults.mode === "split_tunnel"
      ? (defaults.default_routes?.length ? [...defaults.default_routes] : [...routes])
      : [],
    dns: [...dnsServers],
    allowedRoutes: defaults.allowed_routes ?? [],
  };
}

export function resolve(d: PolicyDraft, defaults: Defaults): Resolved | null {
  if ((d.mode === "inherit" || d.dnsMode === "inherit") && !defaults) return null;
  const mode = d.mode === "inherit" ? defaults!.mode : d.mode;
  return {
    mode,
    inherited: d.mode === "inherit",
    routes: mode === "full_tunnel" ? [] : normalize(d.mode === "inherit" ? defaults!.routes : d.routes),
    dns: d.dnsMode === "inherit" ? [...defaults!.dns] : [...d.dns],
    dnsInherited: d.dnsMode === "inherit",
    dhcp: mode === "full_tunnel" && d.dhcp,
    source: d.mode === "inherit" && d.dnsMode === "inherit" ? "服务端默认" : "管理员设置",
  };
}
export const draftFrom = (p?: Resolved): PolicyDraft =>
  p
    ? {
        mode: p.inherited ? "inherit" : p.mode,
        routes: [...p.routes],
        dnsMode: p.dnsInherited ? "inherit" : "override",
        dns: [...p.dns],
        dhcp: p.dhcp,
      }
    : { mode: "inherit", routes: [], dnsMode: "inherit", dns: [], dhcp: false };

export const summary = (p?: Resolved | null) =>
  !p ? "未设置" : p.inherited ? "默认快照" : p.mode === "full_tunnel" ? "全流量" : `指定网段（${p.routes.length} 个）`;
export const modeText = (p: Resolved) => modeTextOf(p.mode) + (p.inherited ? "（服务端默认快照）" : "");
export const routeText = (p: Resolved) =>
  p.mode === "full_tunnel"
    ? "IPv4 默认流量经 VPN；IPv6 行为待按客户端验证" + (p.dhcp ? "；启用 DHCP 路由兼容处理" : "")
    : p.routes.join("、") || "不额外推送业务网段，仅保留 VPN 内网可达";
export const dnsText = (p: Resolved) =>
  (p.dnsInherited ? "继承默认 · " : "覆盖 · ") + (p.dns.join("、") || "不推送 DNS");

export function diff(prev: Resolved | undefined, next: Resolved) {
  if (!prev) return ["首个策略版本：" + summary(next)];
  const out: string[] = [];
  if (prev.mode !== next.mode || prev.inherited !== next.inherited)
    out.push(`模式：${summary(prev)} → ${summary(next)}`);
  const added = next.routes.filter((r) => !prev.routes.includes(r)),
    removed = prev.routes.filter((r) => !next.routes.includes(r));
  if (added.length) out.push("新增路由：" + added.join("、"));
  if (removed.length) out.push("删除路由：" + removed.join("、"));
  if (prev.dns.join() !== next.dns.join() || prev.dnsInherited !== next.dnsInherited)
    out.push(`DNS：${dnsText(prev)} → ${dnsText(next)}`);
  if (prev.dhcp !== next.dhcp) out.push(`DHCP 路由兼容：${prev.dhcp ? "开" : "关"} → ${next.dhcp ? "开" : "关"}`);
  return out.length ? out : ["与当前版本一致（仍会生成新版本记录）"];
}

type Ctx = { defaults: Defaults; allowedRoutes: string[]; allowedDns: string[] };
/** 预检基于服务端批准范围与实际默认值，不再包含任何演示场景分支。 */
export function precheck(d: PolicyDraft, p: Resolved | null, ctx: Ctx): Check[] {
  // Validate the resolved policy (what will actually be submitted) against the
  // server allowlists. Empty allowlist = unrestricted, matching backend Normalize.
  const routeList = p && p.mode === "split_tunnel" ? p.routes : [];
  const errors = [
    ...routeErrors(routeList, ctx.allowedRoutes).filter(Boolean),
    ...dnsErrors(p?.dns ?? [], ctx.allowedDns).filter(Boolean),
  ];
  const list: Check[] = [
    {
      name: "允许网段与 DNS",
      tone: errors.length ? "bad" : d.dnsMode === "override" && !d.dns.length ? "warn" : "ok",
      text: errors.length
        ? errors.join("；")
        : d.dnsMode === "override" && !d.dns.length
          ? "覆盖 DNS 时至少选择一个批准地址"
          : "路由与 DNS 均在服务端批准列表内",
    },
  ];
  if (d.mode === "inherit" || d.dnsMode === "inherit")
    list.push(
      ctx.defaults
        ? {
            name: "服务端默认值",
            tone: "ok",
            text: "按当前默认值生成固定快照，后续修改默认不会回写此证书",
          }
        : {
            name: "服务端默认值",
            tone: "bad",
            text: "服务端默认值未配置，请先在网络管理确认默认值，或改为显式设置",
            to: "/admin/network",
          },
    );
  list.push({
    name: "NAT / 转发覆盖",
    tone: "warn",
    text: "推送路由不等于已允许访问；请确认 NAT 与转发已按批准范围配置",
    to: "/admin/network",
  });
  if (p && p.dns.length)
    list.push(
      p.mode === "full_tunnel" || p.dns.every((a) => p.routes.some((r) => containsRoute(r, a + "/32")))
        ? { name: "DNS 可达性", tone: "ok", text: "所选 DNS 流量将经 VPN" }
        : { name: "DNS 可达性", tone: "warn", text: "所选 DNS 不在推送路由内，客户端将经本地网络访问（待验证）" },
    );
  return list;
}

type Session = { certificateId: string; startedAt: string; endedAt: string | null };
type Holder = {
  unissued?: boolean;
  configReady?: boolean;
  certStatus: string;
  id: string;
  policies?: Policy[];
  appliedPolicy?: number;
  issuedPolicy?: number;
};
export const applied = (d: Holder) => d.policies?.find((p) => p.version === d.appliedPolicy);
export const issued = (d: Holder) => d.policies?.find((p) => p.version === d.issuedPolicy);
export const nextVersion = (d: Holder) => Math.max(0, ...(d.policies ?? []).map((p) => p.version)) + 1;
export function policyState(d: Holder, sessions: Session[], stale: boolean): { label: string; tone: Tone } {
  if (d.unissued) return { label: "未签发", tone: "neutral" };
  if (d.configReady === false) return { label: "策略未就绪", tone: "bad" };
  if (d.certStatus === "revoked") return { label: "配置已清理", tone: "neutral" };
  const p = applied(d);
  if (!p) return { label: "策略未就绪", tone: "warn" };
  const live = sessions.filter((c) => c.certificateId === d.id && !c.endedAt);
  if (stale && live.length) return { label: "会话状态未知", tone: "unk" };
  if (p.appliedAt && live.some((c) => c.startedAt < p.appliedAt!))
    return { label: "已应用，待重连", tone: "warn" };
  if (!live.length && p.appliedAt && !sessions.some((c) => c.certificateId === d.id && c.startedAt >= p.appliedAt!))
    return { label: "配置已就绪，下次连接生效", tone: "neutral" };
  return { label: "已应用", tone: "ok" };
}
export const standalone = (d: { userId: string }) => !d.userId;
