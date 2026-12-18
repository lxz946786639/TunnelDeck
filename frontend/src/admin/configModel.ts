// 仅用于主动开启的本地演示沙箱。三个地址段均为文档示例网段。
export const prefix = "192.0.2.";
export const pool = prefix + "0/27";
export const dnsOptions = ["未配置", "203.0.113.10", "203.0.113.11", "203.0.113.12"];
export const routes = [
  "未配置",
  "198.51.100.0/24",
  "198.51.100.0/25",
  "198.51.100.128/25",
  "198.51.100.0/26",
  "198.51.100.64/26",
  "198.51.100.128/26",
  "198.51.100.192/26",
];
export type Values = Record<string, string>;
export type Kind = "地址池 / IP" | "DNS / 路由" | "NAT" | "OpenVPN";
export type FieldSpec = {
  key: string;
  label: string;
  options?: string[];
  range?: [number, number];
  restart?: boolean;
  hint?: string;
};
// 全局默认流量策略/路由/DNS：仅作为签发时“继承服务端默认”的来源，保存后不回写已签发设备。
export const dnsFields: FieldSpec[] = [
  {
    key: "defaultMode",
    label: "全局默认流量策略",
    options: ["仅转发指定网段", "转发全部 IPv4 流量"],
    hint: "对应签发向导中的“继承服务端默认”",
  },
  {
    key: "route",
    label: "全局默认路由",
    options: routes,
    hint: "仅批准网段；“未配置”表示不额外推送业务网段",
  },
  { key: "dns", label: "全局默认 DNS（首选）", options: dnsOptions },
  { key: "secondary", label: "全局默认 DNS（备用）", options: dnsOptions },
];
export const natFields: FieldSpec[] = [
  { key: "forward", label: "转发开关", options: ["关闭", "开启"] },
  { key: "source", label: "源 VPN CIDR", options: [pool] },
  { key: "destination", label: "批准目的网段", options: routes.slice(1) },
  { key: "egress", label: "出口接口", options: ["演示出口 A", "演示出口 B"] },
  { key: "mode", label: "模式", options: ["不转换", "地址伪装"] },
  { key: "chain", label: "自有规则链", options: ["TunnelDeck 专属链"] },
];
export const serviceFields: FieldSpec[] = [
  { key: "protocol", label: "监听协议", options: ["UDP", "TCP"], restart: true },
  { key: "port", label: "监听端口", range: [1024, 65535], restart: true },
  {
    key: "subnet",
    label: "VPN 网段",
    options: [pool],
    restart: true,
    hint: "绑定演示地址池，不允许任意网段",
  },
  ...dnsFields,
  {
    key: "push",
    label: "全局推送范围",
    options: ["仅按证书策略下发", "全局推送默认路由与 DNS"],
    hint: "全局推送会与证书级路由/DNS策略冲突",
  },
  { key: "allocation", label: "地址分配", options: ["动态与静态", "仅静态"], restart: true },
  { key: "cipher", label: "加密套件", options: ["AES-256-GCM", "AES-128-GCM"], restart: true },
  { key: "limit", label: "会话上限", range: [1, 26], restart: true },
  { key: "interval", label: "Keepalive 间隔（秒）", range: [5, 60], restart: true },
  { key: "timeout", label: "Keepalive 超时（秒）", range: [20, 600], restart: true },
  {
    key: "auth",
    label: "认证策略",
    options: ["设备证书 + CRL 核验"],
    restart: true,
    hint: "强制设备证书，不使用管理台密码",
  },
  { key: "log", label: "日志级别", options: ["错误", "警告", "常规"] },
];
export const base: Values = {
  defaultMode: "仅转发指定网段",
  push: "仅按证书策略下发",
  dns: dnsOptions[1],
  secondary: "未配置",
  route: routes[2],
  forward: "开启",
  source: pool,
  destination: routes[2],
  egress: "演示出口 A",
  mode: "地址伪装",
  chain: natFields[5].options![0],
  protocol: "UDP",
  port: "14430",
  subnet: pool,
  allocation: "动态与静态",
  cipher: "AES-256-GCM",
  limit: "20",
  interval: "10",
  timeout: "60",
  auth: serviceFields.find((f) => f.key === "auth")!.options![0],
  log: "常规",
  "ip:d1": "5",
  "ip:d2": "6",
};
export function ipIssue(value: string, values: Values, key: string) {
  const n = Number(value);
  if (!/^\d{1,2}$/.test(value) || String(n) !== value || n > 31)
    return "超出池范围，末段必须是 0–31 的十进制整数。";
  if (n === 0 || n === 31) return "网络地址和广播地址不可分配。";
  if (n === 1) return "服务端地址不可分配。";
  if (n < 5) return "该地址属于保留段。";
  if (n === 12) return "该地址存在冲突，已隔离。";
  if (n >= 16) return "该地址属于动态范围，不可固定分配。";
  if (Object.entries(values).some(([k, v]) => k.startsWith("ip:") && k !== key && v === value))
    return "地址冲突：已有其他设备占用。";
  return "";
}
export function overlap(a: string, b: string) {
  if (!routes.slice(1).includes(a) || !routes.slice(1).includes(b)) return false;
  const interval = (s: string) => {
    const [ip, len] = s.split("/");
    const n = Number(ip.split(".").pop());
    return [n, n + 2 ** (32 - Number(len))];
  };
  const [l, r] = interval(a),
    [x, y] = interval(b);
  return l < y && x < r;
}
export function validate(fields: FieldSpec[], values: Values, live: number) {
  const errors: string[] = [];
  for (const f of fields) {
    const v = values[f.key] ?? "未配置";
    if (f.key.startsWith("ip:")) {
      const issue = ipIssue(v, values, f.key);
      if (issue) errors.push(issue);
    }
    if (f.options && !f.options.includes(v)) errors.push(f.label + " 不在批准范围。");
    if (f.range && (!/^[1-9]\d*$/.test(v) || +v < f.range[0] || +v > f.range[1]))
      errors.push(`${f.label} 应为 ${f.range.join("–")} 内的整数。`);
  }
  if (values.secondary !== "未配置" && (values.dns === values.secondary || values.dns === "未配置"))
    errors.push("备用 DNS 需要不同的首选 DNS。");
  if (values.forward === "关闭" && values.mode !== "不转换")
    errors.push("转发关闭时不能启用地址转换。");
  if (+values.timeout < 2 * +values.interval) errors.push("Keepalive 超时不得小于间隔的两倍。");
  if (+values.limit < live) errors.push("会话上限小于当前连接数。");
  return errors;
}
