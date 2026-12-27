import { useRouter } from "../../lib/router";
import { fromApiOperation, useOps, useRefreshOnOpsComplete, type Operation } from "../../state/ops";
import { useCallback, useEffect, useState } from "react";
import {
  Activity,
  Archive,
  LockKeyhole,
  MonitorSmartphone,
  Save,
  ShieldCheck,
  Users,
} from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
  Checkbox,
  Field,
  FormActionBar,
  Input,
  PageHeader,
  Select,
  Tabs,
  SearchInput,
  DescList,
} from "../../ds/primitives";
import { DataTable, FilterBar } from "../../ds/table";
import { OpStatusTag, Tag } from "../../ds/status";
import { Drawer, useToast } from "../../ds/overlay";
import { Banner, EmptyState } from "../../ds/feedback";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import { Filter } from "../Inventory";
import {
  getOperation,
  getSystemSettings,
  listAuditEvents,
  saveSystemSettings,
  type ApiSystemSettings,
} from "../../api/admin";
import { invalidateSystemSettings, SYSTEM_SETTINGS_DEFAULTS } from "../../state/systemSettings";
import type { ApiAuditEvent } from "../../api/types";
import Clients from "./Clients";

const resultTone = (x: string): "ok" | "brand" | "bad" | "warn" =>
  ["成功", "succeeded", "success"].includes(x)
    ? "ok"
    : x === "已受理" || x === "accepted" || x === "partial"
      ? "brand"
      : ["失败", "failed", "error"].includes(x)
        ? "bad"
        : "warn";

/** 审计目标类型中文映射。 */
const auditTargetTypeNames: Record<string, string> = {
  certificate: "证书",
  user: "账号",
  certificate_request: "证书申请",
  backup: "备份",
  session: "会话",
  client_package: "客户端安装包",
  system: "系统",
};

/** 审计结果中文映射（原始码保留在 tooltip 中）。 */
const auditResultLabels: Record<string, string> = {
  succeeded: "成功",
  accepted: "已受理",
  failed: "失败",
  disabled: "已停用",
};

/** 审计来源中文映射。 */
const auditSourceLabels: Record<string, string> = {
  api: "API 接口",
  portal: "用户门户",
  orchestrator: "编排器",
  system: "系统",
};

const auditTargetLabel = (x: ApiAuditEvent) => {
  const type = auditTargetTypeNames[x.target_type] || x.target_type;
  const name = x.target_name || x.target_id || "";
  return name ? `${type} · ${name}` : type;
};

/** 审计差异常见键的中文标签，未收录的键回退原始键名。 */
const auditDiffKeyLabels: Record<string, string> = {
  username: "用户名",
  user_id: "用户",
  certificate_id: "证书",
  certificate_name: "证书名称",
  common_name: "通用名称",
  operation_id: "关联任务",
  request_id: "请求 ID",
  type: "类型",
  kind: "类型",
  state: "状态",
  role: "角色",
  display_name: "显示名",
  days: "天数",
  valid_until_before: "原到期时间",
  valid_until_after: "新到期时间",
  certificates_reset: "重置证书数",
  remote_host: "远端地址",
  remote_port: "远端端口",
  routes_found: "发现路由数",
  dns_found: "发现 DNS 数",
  chain: "NAT 链",
  exists: "已存在",
  count: "数量",
  certificate_count: "证书数量",
  revision_id: "配置版本",
  mode: "模式",
  validity_days: "有效期（天）",
  validity_hours: "有效期（小时）",
  fixed_ip: "固定 IP",
  vpn_credential_mode: "凭据模式",
  sha256: "校验和",
  size: "大小",
  filename: "文件",
  audit_events: "审计记录",
  backup_records: "备份记录",
  notifications: "通知",
  vpn_sessions: "VPN 会话",
  source: "来源",
  account_type: "账号类型",
  registration_enabled: "开放注册",
  platform: "平台",
  version: "版本",
  name: "名称",
  publish_crl: "发布 CRL",
  confirm: "已确认",
};

function auditDiffValue(value: unknown): string {
  if (typeof value === "boolean") return value ? "是" : "否";
  if (value === null || value === undefined) return "—";
  if (typeof value === "object") return JSON.stringify(value);
  return String(value);
}

/** 审计差异：中文键名键值列表，折叠保留原始 JSON 供取证。 */
function AuditDiffView({ diff }: { diff?: Record<string, unknown> }) {
  if (!diff || !Object.keys(diff).length) {
    return <span className="text-xs text-ink-3">无差异内容</span>;
  }
  return (
    <div className="space-y-2">
      <ul className="space-y-1">
        {Object.entries(diff).map(([key, value]) => (
          <li key={key} className="flex gap-2 text-xs">
            <span className="w-28 shrink-0 text-ink-3">{auditDiffKeyLabels[key] || key}</span>
            <span className="min-w-0 break-all text-ink">{auditDiffValue(value)}</span>
          </li>
        ))}
      </ul>
      <details>
        <summary className="cursor-pointer text-xs text-ink-3 hover:text-ink">原始 JSON</summary>
        <pre className="mt-1 overflow-x-auto rounded bg-subtle p-2 text-xs text-ink-2">
          {JSON.stringify(diff, null, 2)}
        </pre>
      </details>
    </div>
  );
}

const warnDaysText = (days: number[]) => days.join(", ");

function parseWarnDays(text: string): { value: number[]; error: string } {
  const parts = text
    .split(/[,，\s]+/)
    .map((x) => x.trim())
    .filter(Boolean);
  if (!parts.length) return { value: [], error: "至少配置 1 个提醒梯度" };
  const value: number[] = [];
  for (const part of parts) {
    if (!/^\d+$/.test(part)) return { value: [], error: "梯度必须为 1–3650 的整数" };
    const days = Number(part);
    if (days < 1 || days > 3650) return { value: [], error: "梯度必须为 1–3650 的整数" };
    if (value.includes(days)) return { value: [], error: "梯度不能重复" };
    value.push(days);
  }
  if (value.length > 20) return { value: [], error: "最多配置 20 个梯度" };
  return { value: value.sort((a, b) => b - a), error: "" };
}

type SettingsFormState = {
  default_account_type: "long" | "temp";
  temp_account_default_days: string;
  certificate_limit_per_user: string;
  password_min_length: string;
  cert_expiry_warn_days: string;
  account_expiry_warn_days: string;
  session_idle_minutes: string;
  session_absolute_minutes: string;
  login_limit: string;
  login_lock_minutes: string;
  vpn_auth_fail_limit: string;
  vpn_auth_lock_minutes: string;
  audit_retention_days: string;
  connection_retention_days: string;
  backup_retention_days: string;
  notification_retention_days: string;
  registration_enabled: boolean;
  traffic_alert_enabled: boolean;
  traffic_alert_baseline_multiplier: string;
  traffic_alert_min_rate_mbps: string;
  traffic_alert_max_rate_mbps: string;
};

const int = (x: number) => String(x);

function formFrom(s: ApiSystemSettings): SettingsFormState {
  return {
    default_account_type: s.default_account_type,
    temp_account_default_days: int(s.temp_account_default_days),
    certificate_limit_per_user: int(s.certificate_limit_per_user),
    password_min_length: int(s.password_min_length),
    cert_expiry_warn_days: warnDaysText(s.cert_expiry_warn_days),
    account_expiry_warn_days: int(s.account_expiry_warn_days),
    session_idle_minutes: int(s.session_idle_minutes),
    session_absolute_minutes: int(s.session_absolute_minutes),
    login_limit: int(s.login_limit),
    login_lock_minutes: int(s.login_lock_minutes),
    vpn_auth_fail_limit: int(s.vpn_auth_fail_limit),
    vpn_auth_lock_minutes: int(s.vpn_auth_lock_minutes),
    audit_retention_days: int(s.audit_retention_days),
    connection_retention_days: int(s.connection_retention_days),
    backup_retention_days: int(s.backup_retention_days),
    notification_retention_days: int(s.notification_retention_days),
    registration_enabled: s.registration_enabled,
    traffic_alert_enabled: s.traffic_alert_enabled,
    traffic_alert_baseline_multiplier: String(s.traffic_alert_baseline_multiplier),
    traffic_alert_min_rate_mbps: String(s.traffic_alert_min_rate_mbps),
    traffic_alert_max_rate_mbps: String(s.traffic_alert_max_rate_mbps),
  };
}

function editableKey(s: ApiSystemSettings): string {
  return JSON.stringify({
    default_account_type: s.default_account_type,
    temp_account_default_days: s.temp_account_default_days,
    certificate_limit_per_user: s.certificate_limit_per_user,
    password_min_length: s.password_min_length,
    cert_expiry_warn_days: s.cert_expiry_warn_days,
    account_expiry_warn_days: s.account_expiry_warn_days,
    session_idle_minutes: s.session_idle_minutes,
    session_absolute_minutes: s.session_absolute_minutes,
    login_limit: s.login_limit,
    login_lock_minutes: s.login_lock_minutes,
    vpn_auth_fail_limit: s.vpn_auth_fail_limit,
    vpn_auth_lock_minutes: s.vpn_auth_lock_minutes,
    audit_retention_days: s.audit_retention_days,
    connection_retention_days: s.connection_retention_days,
    backup_retention_days: s.backup_retention_days,
    notification_retention_days: s.notification_retention_days,
    registration_enabled: s.registration_enabled,
    traffic_alert_enabled: s.traffic_alert_enabled,
    traffic_alert_baseline_multiplier: s.traffic_alert_baseline_multiplier,
    traffic_alert_min_rate_mbps: s.traffic_alert_min_rate_mbps,
    traffic_alert_max_rate_mbps: s.traffic_alert_max_rate_mbps,
  });
}

function formToSettings(form: SettingsFormState): ApiSystemSettings {
  return {
    ...SYSTEM_SETTINGS_DEFAULTS,
    default_account_type: form.default_account_type,
    temp_account_default_days: Number(form.temp_account_default_days),
    certificate_limit_per_user: Number(form.certificate_limit_per_user),
    password_min_length: Number(form.password_min_length),
    cert_expiry_warn_days: parseWarnDays(form.cert_expiry_warn_days).value,
    account_expiry_warn_days: Number(form.account_expiry_warn_days),
    session_idle_minutes: Number(form.session_idle_minutes),
    session_absolute_minutes: Number(form.session_absolute_minutes),
    login_limit: Number(form.login_limit),
    login_lock_minutes: Number(form.login_lock_minutes),
    vpn_auth_fail_limit: Number(form.vpn_auth_fail_limit),
    vpn_auth_lock_minutes: Number(form.vpn_auth_lock_minutes),
    audit_retention_days: Number(form.audit_retention_days),
    connection_retention_days: Number(form.connection_retention_days),
    backup_retention_days: Number(form.backup_retention_days),
    notification_retention_days: Number(form.notification_retention_days),
    registration_enabled: form.registration_enabled,
    traffic_alert_enabled: form.traffic_alert_enabled,
    traffic_alert_baseline_multiplier: Number(form.traffic_alert_baseline_multiplier),
    traffic_alert_min_rate_mbps: Number(form.traffic_alert_min_rate_mbps),
    traffic_alert_max_rate_mbps: Number(form.traffic_alert_max_rate_mbps),
    updated_at: "",
  };
}

function validateForm(form: SettingsFormState): string {
  const num = (x: string) => (/^\d+$/.test(x.trim()) ? Number(x.trim()) : NaN);
  const dec = (x: string) => (/^\d+(\.\d+)?$/.test(x.trim()) ? Number(x.trim()) : NaN);
  const intField = (value: number, min: number, max: number, label: string) =>
    !Number.isInteger(value) || value < min || value > max
      ? `${label}必须在 ${min}–${max} 之间`
      : "";
  if (form.default_account_type !== "long" && form.default_account_type !== "temp")
    return "默认账号类型必须为长期或临时";
  for (const [key, min, max, label] of [
    ["temp_account_default_days", 1, 3650, "临时账号默认期限"],
    ["account_expiry_warn_days", 1, 3650, "账号到期提醒"],
    ["certificate_limit_per_user", 1, 100, "每用户证书上限"],
    ["session_idle_minutes", 1, 1440, "会话空闲时长"],
    ["session_absolute_minutes", 1, 14400, "会话绝对时长"],
    ["login_limit", 1, 100, "登录锁定阈值"],
    ["login_lock_minutes", 1, 1440, "登录锁定时长"],
    ["vpn_auth_fail_limit", 1, 100, "VPN 认证锁定阈值"],
    ["vpn_auth_lock_minutes", 1, 1440, "VPN 认证锁定时长"],
  ] as const) {
    const err = intField(num(form[key]), min, max, label);
    if (err) return err;
  }
  const passwordMinLength = num(form.password_min_length);
  if (!Number.isInteger(passwordMinLength) || passwordMinLength < 6 || passwordMinLength > 128)
    return "密码最小长度必须在 6–128 位之间";
  for (const [key, label] of [
    ["audit_retention_days", "审计记录保留期限"],
    ["connection_retention_days", "连接记录保留期限"],
    ["backup_retention_days", "备份保留期限"],
    ["notification_retention_days", "通知保留期限"],
  ] as const) {
    const value = num(form[key]);
    if ((value !== 0 && !Number.isInteger(value)) || (value !== 0 && (value < 1 || value > 3650)))
      return `${label}必须为 0（禁用）或 1–3650 天`;
  }
  const multiplier = dec(form.traffic_alert_baseline_multiplier);
  if (Number.isNaN(multiplier) || multiplier < 1 || multiplier > 1000)
    return "异常流量基线倍数必须在 1–1000 之间";
  const floor = dec(form.traffic_alert_min_rate_mbps);
  if (Number.isNaN(floor) || floor < 0 || floor > 100000)
    return "异常流量告警下限必须在 0–100000 Mbps 之间";
  const cap = dec(form.traffic_alert_max_rate_mbps);
  if (Number.isNaN(cap) || cap < 0 || cap > 100000)
    return "异常流量告警上限必须为 0（禁用）或 0–100000 Mbps 之间的值";
  if (cap > 0 && cap < floor) return "异常流量告警上限不能低于下限";
  if (parseWarnDays(form.cert_expiry_warn_days).error)
    return "证书到期提醒：" + parseWarnDays(form.cert_expiry_warn_days).error;
  return "";
}

function Policies() {
  const toast = useToast();
  const [form, setForm] = useState<SettingsFormState | null>(null);
  const [original, setOriginal] = useState<ApiSystemSettings | null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await getSystemSettings();
      setOriginal(res.settings);
      setForm(formFrom(res.settings));
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const set = (patch: Partial<SettingsFormState>) =>
    setForm((prev) => (prev ? { ...prev, ...patch } : prev));

  const save = async () => {
    if (!form) return;
    const validation = validateForm(form);
    if (validation) {
      setError(validation);
      return;
    }
    setSaving(true);
    setError("");
    try {
      const res = await saveSystemSettings(formToSettings(form));
      invalidateSystemSettings();
      setOriginal(res.settings);
      setForm(formFrom(res.settings));
      toast({
        tone: "ok",
        title: "全局策略已保存",
        desc: "新值立即生效：新登录、建号与校验将使用更新后的策略。",
      });
      void load();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setSaving(false);
    }
  };

  const reset = () => {
    if (original) setForm(formFrom(original));
    setError("");
  };

  const changed =
    form !== null &&
    original !== null &&
    editableKey(formToSettings(form)) !== editableKey(original);

  return (
    <div className="space-y-4">
      <Banner tone="neutral">
        全局策略保存后立即生效：新登录会话、新账号与证书校验、证书告警与数据清理均使用此处配置；已签发的会话与数据不受影响。
      </Banner>
      {error && <Banner tone="bad">{error}</Banner>}
      {loading && (
        <Card>
          <div className="px-5 py-10 text-center text-ink-2">正在加载全局策略…</div>
        </Card>
      )}
      {form && !loading && (
        <div className="grid gap-4 lg:grid-cols-2">
          <Card>
            <CardHeader
              title={
                <span className="flex items-center gap-2">
                  <Users size={18} className="text-ok" />
                  账号策略
                </span>
              }
            />
            <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
              <Field label="默认账号类型" hint="新建账号对话框的默认选择">
                <Select
                  value={form.default_account_type}
                  onChange={(e) => set({ default_account_type: e.target.value as "long" | "temp" })}
                >
                  <option value="long">长期账号</option>
                  <option value="temp">临时账号</option>
                </Select>
              </Field>
              <Field label="临时账号默认期限（天）" hint="1–3650">
                <Input
                  inputMode="numeric"
                  value={form.temp_account_default_days}
                  onChange={(e) => set({ temp_account_default_days: e.target.value })}
                />
              </Field>
              <Field
                label="账号到期提醒（天）"
                hint="1–3650；有效临时账号剩余有效期不超过该天数时生成告警"
              >
                <Input
                  inputMode="numeric"
                  value={form.account_expiry_warn_days}
                  onChange={(e) => set({ account_expiry_warn_days: e.target.value })}
                />
              </Field>
            </div>
            <div className="border-t border-line px-4 py-3">
              <Checkbox
                checked={form.registration_enabled}
                onChange={(v) => set({ registration_enabled: v })}
                label="开放用户注册"
              />
              <p className="mt-1 text-xs text-ink-3">
                默认关闭；开启后登录页展示注册入口，注册接口同时生效。关闭时注册接口拒绝新用户注册。
              </p>
            </div>
          </Card>
          <Card>
            <CardHeader
              title={
                <span className="flex items-center gap-2">
                  <MonitorSmartphone size={18} className="text-brand" />
                  证书策略
                </span>
              }
            />
            <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
              <Field label="每用户证书上限（台）" hint="1–100；影响签发与申请的额度校验">
                <Input
                  inputMode="numeric"
                  value={form.certificate_limit_per_user}
                  onChange={(e) => set({ certificate_limit_per_user: e.target.value })}
                />
              </Field>
              <Field
                label="证书到期提醒梯度（天）"
                hint="逗号分隔，1–3650，去重后自动降序；保存后每轮检测对每个梯度生成告警"
              >
                <Input
                  value={form.cert_expiry_warn_days}
                  onChange={(e) => set({ cert_expiry_warn_days: e.target.value })}
                  placeholder="30, 14, 7, 1"
                />
              </Field>
            </div>
          </Card>
          <Card>
            <CardHeader
              title={
                <span className="flex items-center gap-2">
                  <ShieldCheck size={18} className="text-brand" />
                  会话与安全
                </span>
              }
            />
            <div className="flex flex-col gap-5 px-4 py-4">
              <div>
                <p className="mb-3 text-xs font-semibold text-ink-3">会话时长</p>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label="会话空闲时长（分钟）" hint="1–1440；新登录生效">
                    <Input
                      inputMode="numeric"
                      value={form.session_idle_minutes}
                      onChange={(e) => set({ session_idle_minutes: e.target.value })}
                    />
                  </Field>
                  <Field label="会话绝对时长（分钟）" hint="1–14400；新登录生效">
                    <Input
                      inputMode="numeric"
                      value={form.session_absolute_minutes}
                      onChange={(e) => set({ session_absolute_minutes: e.target.value })}
                    />
                  </Field>
                </div>
              </div>
              <div>
                <p className="mb-3 text-xs font-semibold text-ink-3">认证与锁定</p>
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label="登录锁定阈值（次）" hint="1–100；连续失败达到该次数即锁定">
                    <Input
                      inputMode="numeric"
                      value={form.login_limit}
                      onChange={(e) => set({ login_limit: e.target.value })}
                    />
                  </Field>
                  <Field label="登录锁定时长（分钟）" hint="1–1440">
                    <Input
                      inputMode="numeric"
                      value={form.login_lock_minutes}
                      onChange={(e) => set({ login_lock_minutes: e.target.value })}
                    />
                  </Field>
                  <Field
                    label="VPN 认证锁定阈值（次）"
                    hint="1–100；VPN 连接密码连续输错达到该次数即锁定"
                  >
                    <Input
                      inputMode="numeric"
                      value={form.vpn_auth_fail_limit}
                      onChange={(e) => set({ vpn_auth_fail_limit: e.target.value })}
                    />
                  </Field>
                  <Field label="VPN 认证锁定时长（分钟）" hint="1–1440；到期自动解锁">
                    <Input
                      inputMode="numeric"
                      value={form.vpn_auth_lock_minutes}
                      onChange={(e) => set({ vpn_auth_lock_minutes: e.target.value })}
                    />
                  </Field>
                  <Field label="密码最小长度（位）" hint="6–128；影响所有密码校验">
                    <Input
                      inputMode="numeric"
                      value={form.password_min_length}
                      onChange={(e) => set({ password_min_length: e.target.value })}
                    />
                  </Field>
                </div>
              </div>
            </div>
          </Card>
          <Card>
            <CardHeader
              title={
                <span className="flex items-center gap-2">
                  <Activity size={18} className="text-warn" />
                  异常流量告警
                </span>
              }
              desc="按证书检测流量突增；默认开启"
            />
            <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
              <Field label="基线倍数" hint="1–1000；当前 5 分钟速率超过证书自身基线的该倍数时告警">
                <Input
                  inputMode="decimal"
                  value={form.traffic_alert_baseline_multiplier}
                  onChange={(e) => set({ traffic_alert_baseline_multiplier: e.target.value })}
                />
              </Field>
              <Field label="告警下限（Mbps）" hint="0–100000；低于该速率不告警，防止空闲链路误报">
                <Input
                  inputMode="decimal"
                  value={form.traffic_alert_min_rate_mbps}
                  onChange={(e) => set({ traffic_alert_min_rate_mbps: e.target.value })}
                />
              </Field>
              <Field
                label="告警上限（Mbps）"
                hint="0 表示禁用；达到该绝对速率即告警；证书无足够基线历史时仅上限可触发"
              >
                <Input
                  inputMode="decimal"
                  value={form.traffic_alert_max_rate_mbps}
                  onChange={(e) => set({ traffic_alert_max_rate_mbps: e.target.value })}
                />
              </Field>
            </div>
            <div className="border-t border-line px-4 py-3">
              <Checkbox
                checked={form.traffic_alert_enabled}
                onChange={(v) => set({ traffic_alert_enabled: v })}
                label="启用异常流量告警"
              />
              <p className="mt-1 text-xs text-ink-3">
                开启后每分钟检测一次：连续两轮超过基线倍数且达到下限、或达到绝对上限时生成告警；流量恢复正常后自动解决。
              </p>
            </div>
          </Card>
          <Card>
            <CardHeader
              title={
                <span className="flex items-center gap-2">
                  <Archive size={18} className="text-warn" />
                  保留与备份
                </span>
              }
              desc="0 表示禁用该类自动清理"
            />
            <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
              <Field label="审计记录保留期限（天）" hint="0 禁用；1–3650">
                <Input
                  inputMode="numeric"
                  value={form.audit_retention_days}
                  onChange={(e) => set({ audit_retention_days: e.target.value })}
                />
              </Field>
              <Field label="连接记录保留期限（天）" hint="0 禁用；1–3650">
                <Input
                  inputMode="numeric"
                  value={form.connection_retention_days}
                  onChange={(e) => set({ connection_retention_days: e.target.value })}
                />
              </Field>
              <Field label="备份保留期限（天）" hint="0 禁用；1–3650；到期自动删除归档与记录">
                <Input
                  inputMode="numeric"
                  value={form.backup_retention_days}
                  onChange={(e) => set({ backup_retention_days: e.target.value })}
                />
              </Field>
              <Field
                label="通知保留期限（天）"
                hint="0 禁用；1–3650；仅自动删除已处理通知，待处理通知始终保留"
              >
                <Input
                  inputMode="numeric"
                  value={form.notification_retention_days}
                  onChange={(e) => set({ notification_retention_days: e.target.value })}
                />
              </Field>
            </div>
          </Card>
        </div>
      )}
      {form && !loading && (
        <FormActionBar
          changed={changed}
          saving={saving}
          saveIcon={<Save size={14} />}
          onSave={() => void save()}
          onReset={reset}
        />
      )}
      {original && !loading && (
        <p className="text-xs text-ink-2">
          最近更新：{original.updated_at ? fmtDateTime(original.updated_at) : "—"}
        </p>
      )}
    </div>
  );
}

function Journal({ request }: { request: string }) {
  const { openOp } = useOps();
  const [entries, setEntries] = useState<ApiAuditEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [filters, set] = useState<Record<string, string>>({ request });
  const [selected, show] = useState<ApiAuditEvent>();
  const [detail, setDetail] = useState<Operation | null>(null);

  const reload = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await listAuditEvents();
      setEntries(res.items);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, []);
  useRefreshOnOpsComplete(() => reload());
  useEffect(() => {
    void reload();
  }, [reload]);

  const openDetail = (ev: ApiAuditEvent) => {
    show(ev);
    setDetail(null);
    // The linked operation (if any) is resolved server-side through the
    // shared request_id; target_id points at the entity, not an operation.
    const operationId = (ev.operation_id || "").trim();
    if (operationId) {
      void (async () => {
        try {
          const res = await getOperation(operationId);
          setDetail(fromApiOperation(res.operation));
        } catch (cause) {
          setError(requestFailureMessage(cause, "关联任务详情读取失败"));
        }
      })();
    }
  };

  const control = (k: string) => ({
    value: filters[k] || "",
    set: (v: string) => set({ ...filters, [k]: v }),
  });
  const rows = entries.filter(
    (x) =>
      (["actor", "action", "request_id", "target_id"] as const).every((k) => {
        const q = (filters[k] || "").trim().toLowerCase();
        if (!q) return true;
        // Action and target searches also match the Chinese label and name.
        if (k === "action") {
          return `${x.action} ${x.action_label ?? ""}`.toLowerCase().includes(q);
        }
        if (k === "target_id") {
          return `${x.target_id ?? ""} ${x.target_name ?? ""}`.toLowerCase().includes(q);
        }
        return String(x[k] ?? "")
          .toLowerCase()
          .includes(q);
      }) && (["source", "result"] as const).every((k) => !filters[k] || x[k] === filters[k]),
  );
  return (
    <div className="space-y-4">
      <div className="flex items-center gap-2 text-sm text-ink-2">
        <LockKeyhole size={15} />
        审计仅追加，不可修改或删除。列表时间为 {fmtDateTime(entries[0]?.created_at, true).slice(-9)}
      </div>
      {error && <Banner tone="bad">{error}</Banner>}
      <Card>
        <FilterBar>
          {(["actor", "action", "request_id", "target_id"] as const).map((k, i) => (
            <SearchInput
              key={k}
              className="w-40"
              placeholder={["搜索操作者", "搜索动作", "搜索请求 ID", "搜索目标"][i]}
              value={control(k).value}
              onChange={control(k).set}
            />
          ))}
          {(["source", "result"] as const).map((k, i) => (
            <Filter
              key={k}
              label={["全部来源", "全部结果"][i]}
              options={[...new Set(entries.map((x) => x[k]).filter(Boolean))].map((v) => ({
                value: v,
                label: (k === "source" ? auditSourceLabels[v] : auditResultLabels[v]) || v,
              }))}
              {...control(k)}
            />
          ))}
          <Button variant="ghost" onClick={() => set({})}>
            重置
          </Button>
        </FilterBar>
        <DataTable
          key={JSON.stringify(filters)}
          rows={rows}
          rowKey={(x) => x.id}
          pageSize={10}
          state={loading ? "loading" : rows.length ? "ready" : "empty"}
          onRowClick={openDetail}
          columns={[
            {
              key: "created_at",
              title: "操作时间",
              sortValue: (x) => x.created_at,
              render: (x) => fmtDateTime(x.created_at, true),
            },
            { key: "actor", title: "操作者", render: (x) => x.actor || "系统" },
            {
              key: "action",
              title: "动作",
              render: (x) => (
                <span className="block max-w-52">
                  <span className="block truncate">{x.action_label || x.action}</span>
                  {x.action_label && x.action_label !== x.action && (
                    <span className="block truncate font-mono text-xs text-ink-3">{x.action}</span>
                  )}
                </span>
              ),
            },
            {
              key: "target",
              title: "目标",
              render: (x) => (
                <span className="block max-w-44 truncate" title={x.target_id}>
                  {auditTargetLabel(x)}
                </span>
              ),
            },
            {
              key: "result",
              title: "结果",
              render: (x) => (
                <span title={x.result}>
                  <Tag tone={resultTone(x.result)}>{auditResultLabels[x.result] || x.result}</Tag>
                </span>
              ),
            },
            {
              key: "request_id",
              title: "请求 ID",
              render: (x) => (
                <button className="font-mono text-xs text-brand">{x.request_id}</button>
              ),
            },
            {
              key: "source",
              title: "来源",
              render: (x) => auditSourceLabels[x.source] || x.source,
            },
            {
              key: "open",
              title: "操作",
              render: (x) => (
                <button className="text-brand" onClick={() => openDetail(x)}>
                  详情
                </button>
              ),
            },
          ]}
        />
        {!loading && !rows.length && <EmptyState compact title="暂无匹配的审计记录" />}
      </Card>
      {selected && (
        <Drawer
          open
          onClose={() => {
            show(undefined);
            setDetail(null);
          }}
          title="审计事件详情"
        >
          <DescList
            items={[
              { label: "操作者", value: selected.actor || "系统" },
              {
                label: "动作",
                value: (
                  <span>
                    {selected.action_label || selected.action}
                    {selected.action_label && selected.action_label !== selected.action && (
                      <span className="mt-0.5 block font-mono text-xs text-ink-3">
                        {selected.action}
                      </span>
                    )}
                  </span>
                ),
              },
              {
                label: "目标",
                value: (
                  <span>
                    {auditTargetLabel(selected)}
                    {selected.target_id && selected.target_id !== selected.target_name && (
                      <span className="mt-0.5 block break-all font-mono text-xs text-ink-3">
                        {selected.target_id}
                      </span>
                    )}
                  </span>
                ),
              },
              {
                label: "结果",
                value: (
                  <span title={selected.result}>
                    <Tag tone={resultTone(selected.result)}>
                      {auditResultLabels[selected.result] || selected.result}
                    </Tag>
                  </span>
                ),
              },
              { label: "北京时间（UTC+08:00）", value: fmtDateTime(selected.created_at, true) },
              {
                label: "UTC 时间",
                value: selected.created_at.replace("T", " ").slice(0, 19),
              },
              { label: "来源", value: auditSourceLabels[selected.source] || selected.source },
              {
                label: "请求 ID",
                value: <span className="font-mono text-xs">{selected.request_id}</span>,
              },
              {
                label: "关联任务",
                value: detail ? (
                  <button
                    className="inline-flex items-center gap-1.5 text-brand"
                    onClick={() => openOp(detail.id)}
                  >
                    {detail.title}
                    <OpStatusTag status={detail.status} />
                  </button>
                ) : selected.operation_id ? (
                  "加载中…"
                ) : (
                  "—"
                ),
              },
            ]}
          />
          <Banner className="mt-6" title="审计差异（已脱敏）" tone="neutral">
            <AuditDiffView diff={selected.diff} />
          </Banner>
          <Button
            className="mt-4"
            onClick={() => {
              set({ request_id: selected.request_id });
              show(undefined);
              setDetail(null);
            }}
          >
            仅查看同一请求
          </Button>
        </Drawer>
      )}
    </div>
  );
}

export default function System() {
  const { path } = useRouter();
  const request = new URLSearchParams(path.split("?")[1] ?? "").get("request") || "";
  const [tab, choose] = useState<"全局策略" | "操作审计" | "客户端安装包">(
    request ? "操作审计" : "全局策略",
  );
  return (
    <>
      <PageHeader title="系统管理" />
      <div className="mb-5 overflow-auto">
        <Tabs
          className="min-w-max"
          tabs={[
            { key: "全局策略", label: "全局策略" },
            { key: "操作审计", label: "操作审计" },
            { key: "客户端安装包", label: "客户端安装包" },
          ]}
          value={tab}
          onChange={choose}
        />
      </div>
      {tab === "全局策略" ? (
        <Policies />
      ) : tab === "操作审计" ? (
        <Journal request={request} />
      ) : (
        <Clients />
      )}
    </>
  );
}
