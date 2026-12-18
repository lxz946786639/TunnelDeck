import { dnsOptions, pool, routes, type Values } from "../admin/configModel";
import type { Tone } from "../ds/status";

// 证书级路由/DNS策略。仅保存结构化字段，不生成或展示任何 OpenVPN 指令、CCD 原文。
export type Policy = {
  version: number;
  mode: "full" | "split";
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
  mode: "inherit" | "full" | "split";
  routes: string[];
  dnsMode: "inherit" | "override";
  dns: string[];
  dhcp: boolean;
};
export type Defaults = { mode: "full" | "split"; routes: string[]; dns: string[] } | null;
export type Resolved = Pick<
  Policy,
  "mode" | "inherited" | "routes" | "dns" | "dnsInherited" | "dhcp" | "source"
>;
export type Check = { name: string; tone: "ok" | "warn" | "bad"; text: string; to?: string };

export const approvedRoutes = routes.slice(1);
export const approvedDns = dnsOptions.slice(1);
export const fullDefault = "转发全部 IPv4 流量";
export const globalPush = "全局推送默认路由与 DNS";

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
const inside = (outer: string, inner: string) => {
  const a = parseCidr(outer),
    b = parseCidr(inner);
  return !!a && !!b && a.start <= b.start && b.end <= a.end;
};
const overlaps = (x: string, y: string) => {
  const a = parseCidr(x),
    b = parseCidr(y);
  return !!a && !!b && a.start < b.end && b.start < a.end;
};
const hostIn = (address: string, cidr: string) => {
  const n = octets(address),
    c = parseCidr(cidr);
  return n !== null && !!c && c.start <= n && n < c.end;
};

/** 每行一个错误信息（空字符串表示通过），用于表单就地提示。 */
export function routeErrors(list: string[]) {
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
    if (overlaps(pool, v)) return `与 VPN 网段 ${pool} 冲突`;
    if (!approvedRoutes.some((a) => inside(a, v))) return "不在批准路由范围内";
    return "";
  });
}
export const normalize = (list: string[]) =>
  [...new Set(list.map(canonical))].sort((a, b) => parseCidr(a)!.start - parseCidr(b)!.start);

export function defaultsFrom(values: Values, demo: boolean): Defaults {
  if (!demo) return null;
  return {
    mode: values.defaultMode === fullDefault ? "full" : "split",
    routes: values.route && values.route !== "未配置" ? [values.route] : [],
    dns: [values.dns, values.secondary].filter((v) => v && v !== "未配置"),
  };
}
export function resolve(d: PolicyDraft, defaults: Defaults): Resolved | null {
  if ((d.mode === "inherit" || d.dnsMode === "inherit") && !defaults) return null;
  const mode = d.mode === "inherit" ? defaults!.mode : d.mode;
  return {
    mode,
    inherited: d.mode === "inherit",
    routes:
      mode === "full" ? [] : normalize(d.mode === "inherit" ? defaults!.routes : d.routes),
    dns: d.dnsMode === "inherit" ? [...defaults!.dns] : [...d.dns],
    dnsInherited: d.dnsMode === "inherit",
    dhcp: mode === "full" && d.dhcp,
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
  !p ? "未设置" : p.inherited ? "默认快照" : p.mode === "full" ? "全流量" : `指定网段（${p.routes.length} 个）`;
export const modeText = (p: Resolved) =>
  (p.mode === "full" ? "转发全部 IPv4 流量" : "仅转发指定网段") +
  (p.inherited ? "（服务端默认快照）" : "");
export const routeText = (p: Resolved) =>
  p.mode === "full"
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

type Ctx = { defaults: Defaults; values: Values; demo: boolean; scenario: string };
export function precheck(d: PolicyDraft, p: Resolved | null, ctx: Ctx): Check[] {
  const errors = d.mode === "split" ? routeErrors(d.routes).filter(Boolean) : [];
  const conflict = p?.routes.some((r) => overlaps(pool, r)) || errors.some((e) => e.includes("VPN 网段"));
  const list: Check[] = [
    {
      name: "允许网段与 DNS",
      tone: errors.length || (d.dnsMode === "override" && !d.dns.length) ? "bad" : "ok",
      text: errors.length
        ? errors[0]
        : d.dnsMode === "override" && !d.dns.length
          ? "覆盖 DNS 时至少选择一个批准地址"
          : "路由与 DNS 均在批准列表内（演示数据，生产白名单待核实）",
    },
    {
      name: "VPN 网段冲突",
      tone: conflict ? "bad" : "ok",
      text: conflict ? `存在与 VPN 网段 ${pool} 重叠的路由` : "未发现与 VPN 网段重叠的路由",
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
            text: "服务端默认策略待核实，请先在网络管理确认默认值，或改为显式设置",
            to: "/admin/network",
          },
    );
  if (!ctx.demo)
    list.push({
      name: "NAT / 转发覆盖",
      tone: "warn",
      text: "现场 NAT 与转发配置待核实；已推送路由不等于已允许访问",
      to: "/admin/network",
    });
  else if (p) {
    const forward = ctx.values.forward === "开启";
    const uncovered =
      p.mode === "split" ? p.routes.filter((r) => !forward || !inside(ctx.values.destination, r)) : [];
    const exit = forward && ctx.values.mode === "地址伪装";
    list.push(
      p.mode === "full"
        ? exit
          ? { name: "NAT / 转发覆盖", tone: "ok", text: "全流量具备演示出口地址转换覆盖" }
          : { name: "NAT / 转发覆盖", tone: "bad", text: "全流量缺少可用出口转发或地址转换", to: "/admin/network" }
        : uncovered.length
          ? { name: "NAT / 转发覆盖", tone: "bad", text: "以下路由未被转发覆盖：" + uncovered.join("、"), to: "/admin/network" }
          : { name: "NAT / 转发覆盖", tone: "ok", text: p.routes.length ? "推送网段均在批准转发范围内" : "未推送业务网段，无需额外覆盖" },
    );
  }
  list.push(
    ctx.scenario === "conflict" || (ctx.demo && ctx.values.push === globalPush)
      ? {
          name: "全局强制推送",
          tone: "bad",
          text: "服务配置存在全局路由/DNS推送，会与证书级策略冲突",
          to: "/admin/service",
        }
      : ctx.demo
        ? { name: "全局强制推送", tone: "ok", text: "未发现冲突" }
        : { name: "全局强制推送", tone: "warn", text: "现场全局推送配置待核实", to: "/admin/service" },
    ctx.scenario === "phase0"
      ? {
          name: "目标版本 / 客户端验证",
          tone: "bad",
          text: "阶段 0 能力（OpenVPN 2.7.10 按证书下发路由/DNS）尚未验证，暂停签发",
        }
      : {
          name: "目标版本 / 客户端验证",
          tone: "warn",
          text: "演示视为阶段 0 已通过；目标客户端实收表现待验证",
        },
  );
  if (p && p.dns.length)
    list.push(
      p.mode === "full" || p.dns.every((a) => p.routes.some((r) => hostIn(a, r)))
        ? { name: "DNS 可达性", tone: "ok", text: "所选 DNS 流量将经 VPN" }
        : { name: "DNS 可达性", tone: "warn", text: "所选 DNS 不在推送路由内，客户端将经本地网络访问（待验证）" },
    );
  return list;
}

type Session = { deviceId: string; startedAt: string; endedAt: string | null };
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
  const live = sessions.filter((c) => c.deviceId === d.id && !c.endedAt);
  if (stale && live.length) return { label: "会话状态未知", tone: "unk" };
  if (p.appliedAt && live.some((c) => c.startedAt < p.appliedAt!))
    return { label: "已应用，待重连", tone: "warn" };
  if (!live.length && p.appliedAt && !sessions.some((c) => c.deviceId === d.id && c.startedAt >= p.appliedAt!))
    return { label: "配置已就绪，下次连接生效", tone: "neutral" };
  return { label: "已应用", tone: "ok" };
}
export const standalone = (d: { userId: string }) => !d.userId;
