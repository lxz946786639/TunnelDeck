import { useRouter } from "../../lib/router";
import { useOps, useRefreshOnOpsComplete } from "../../state/ops";
import { useCallback, useEffect, useState } from "react";
import { LockKeyhole, Save, ShieldCheck } from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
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
import { Tag } from "../../ds/status";
import { Drawer, useToast } from "../../ds/overlay";
import { Banner, EmptyState } from "../../ds/feedback";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import { Filter } from "../Inventory";
import { getOperation, getSystemSettings, listAuditEvents, saveSystemSettings, type ApiOperation, type ApiSystemSettings } from "../../api/admin";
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
  rpo_target: string;
  rto_target: string;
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
    rpo_target: s.rpo_target,
    rto_target: s.rto_target,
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
    rpo_target: s.rpo_target,
    rto_target: s.rto_target,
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
    rpo_target: form.rpo_target.trim(),
    rto_target: form.rto_target.trim(),
    updated_at: "",
  };
}

function validateForm(form: SettingsFormState): string {
  const num = (x: string) => (/^\d+$/.test(x.trim()) ? Number(x.trim()) : NaN);
  const intField = (value: number, min: number, max: number, label: string) =>
    !Number.isInteger(value) || value < min || value > max ? `${label}必须在 ${min}–${max} 之间` : "";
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
  if (parseWarnDays(form.cert_expiry_warn_days).error) return "证书到期提醒：" + parseWarnDays(form.cert_expiry_warn_days).error;
  if (form.rpo_target.length > 120 || form.rto_target.length > 120) return "RPO / RTO 说明不能超过 120 个字符";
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

  const set = (patch: Partial<SettingsFormState>) => setForm((prev) => (prev ? { ...prev, ...patch } : prev));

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

  const changed = form !== null && original !== null && editableKey(formToSettings(form)) !== editableKey(original);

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
            <CardHeader title={<span className="flex items-center gap-2"><ShieldCheck size={18} className="text-ok" />账号与证书</span>} />
            <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
              <Field label="默认账号类型" hint="新建账号对话框的默认选择">
                <Select value={form.default_account_type} onChange={(e) => set({ default_account_type: e.target.value as "long" | "temp" })}>
                  <option value="long">长期账号</option>
                  <option value="temp">临时账号</option>
                </Select>
              </Field>
              <Field label="临时账号默认期限（天）" hint="1–3650">
                <Input inputMode="numeric" value={form.temp_account_default_days} onChange={(e) => set({ temp_account_default_days: e.target.value })} />
              </Field>
              <Field label="账号到期提醒（天）" hint="1–3650；有效临时账号剩余有效期不超过该天数时生成告警">
                <Input inputMode="numeric" value={form.account_expiry_warn_days} onChange={(e) => set({ account_expiry_warn_days: e.target.value })} />
              </Field>
              <Field label="每用户证书上限（台）" hint="1–100；影响签发与申请的额度校验">
                <Input inputMode="numeric" value={form.certificate_limit_per_user} onChange={(e) => set({ certificate_limit_per_user: e.target.value })} />
              </Field>
              <Field label="密码最小长度（位）" hint="6–128；影响所有密码校验">
                <Input inputMode="numeric" value={form.password_min_length} onChange={(e) => set({ password_min_length: e.target.value })} />
              </Field>
            </div>
          </Card>
          <Card>
            <CardHeader title={<span className="flex items-center gap-2"><ShieldCheck size={18} className="text-brand" />会话与安全</span>} />
            <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
              <Field label="会话空闲时长（分钟）" hint="1–1440；新登录生效">
                <Input inputMode="numeric" value={form.session_idle_minutes} onChange={(e) => set({ session_idle_minutes: e.target.value })} />
              </Field>
              <Field label="会话绝对时长（分钟）" hint="1–14400；新登录生效">
                <Input inputMode="numeric" value={form.session_absolute_minutes} onChange={(e) => set({ session_absolute_minutes: e.target.value })} />
              </Field>
              <Field label="登录锁定阈值（次）" hint="1–100；连续失败达到该次数即锁定">
                <Input inputMode="numeric" value={form.login_limit} onChange={(e) => set({ login_limit: e.target.value })} />
              </Field>
              <Field label="登录锁定时长（分钟）" hint="1–1440">
                <Input inputMode="numeric" value={form.login_lock_minutes} onChange={(e) => set({ login_lock_minutes: e.target.value })} />
              </Field>
              <Field label="VPN 认证锁定阈值（次）" hint="1–100；VPN 连接密码连续输错达到该次数即锁定">
                <Input inputMode="numeric" value={form.vpn_auth_fail_limit} onChange={(e) => set({ vpn_auth_fail_limit: e.target.value })} />
              </Field>
              <Field label="VPN 认证锁定时长（分钟）" hint="1–1440；到期自动解锁">
                <Input inputMode="numeric" value={form.vpn_auth_lock_minutes} onChange={(e) => set({ vpn_auth_lock_minutes: e.target.value })} />
              </Field>
            </div>
          </Card>
          <Card>
            <CardHeader title={<span className="flex items-center gap-2"><ShieldCheck size={18} className="text-warn" />保留与备份</span>} desc="0 表示禁用该类自动清理" />
            <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
              <Field label="审计记录保留期限（天）" hint="0 禁用；1–3650">
                <Input inputMode="numeric" value={form.audit_retention_days} onChange={(e) => set({ audit_retention_days: e.target.value })} />
              </Field>
              <Field label="连接记录保留期限（天）" hint="0 禁用；1–3650">
                <Input inputMode="numeric" value={form.connection_retention_days} onChange={(e) => set({ connection_retention_days: e.target.value })} />
              </Field>
              <Field label="备份保留期限（天）" hint="0 禁用；1–3650；到期自动删除归档与记录">
                <Input inputMode="numeric" value={form.backup_retention_days} onChange={(e) => set({ backup_retention_days: e.target.value })} />
              </Field>              <Field label="通知保留期限（天）" hint="0 禁用；1–3650；仅自动删除已处理通知，待处理通知始终保留">
                <Input inputMode="numeric" value={form.notification_retention_days} onChange={(e) => set({ notification_retention_days: e.target.value })} />
              </Field>
            </div>
          </Card>
          <Card>
            <CardHeader title={<span className="flex items-center gap-2"><ShieldCheck size={18} className="text-brand" />证书提醒</span>} />
            <div className="grid gap-4 px-4 py-4">
              <Field
                label="证书到期提醒梯度（天）"
                hint="逗号分隔，1–3650，去重后自动降序；保存后每轮检测对每个梯度生成告警"
              >
                <Input value={form.cert_expiry_warn_days} onChange={(e) => set({ cert_expiry_warn_days: e.target.value })} placeholder="30, 14, 7, 1" />
              </Field>
              <Field label="RPO 目标说明" hint="仅保存与展示，不驱动执行逻辑">
                <Input value={form.rpo_target} onChange={(e) => set({ rpo_target: e.target.value })} placeholder="例如：数据丢失不超过 4 小时" />
              </Field>
              <Field label="RTO 目标说明" hint="仅保存与展示，不驱动执行逻辑">
                <Input value={form.rto_target} onChange={(e) => set({ rto_target: e.target.value })} placeholder="例如：服务恢复不超过 1 小时" />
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
  const [detail, setDetail] = useState<ApiOperation | null>(null);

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
    const target = (ev.target_id || "").trim();
    if (target) {
      void (async () => {
        try {
          const res = await getOperation(target);
          setDetail(res.operation);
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
  const rows = entries.filter((x) =>
    (["actor", "action", "request_id", "target_id"] as const).every((k) =>
      String(x[k] ?? "").toLowerCase().includes((filters[k] || "").trim().toLowerCase()),
    ) &&
    (["source", "result"] as const).every((k) => !filters[k] || x[k] === filters[k]),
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
              options={[...new Set(entries.map((x) => x[k]).filter(Boolean))]}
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
            { key: "actor", title: "操作者" },
            { key: "action", title: "动作" },
            {
              key: "target",
              title: "目标",
              render: (x) => (
                <span className="block max-w-44 truncate">
                  {x.target_type}
                  {x.target_id ? " · " + x.target_id : ""}
                </span>
              ),
            },
            {
              key: "result",
              title: "结果",
              render: (x) => <Tag tone={resultTone(x.result)}>{x.result}</Tag>,
            },
            {
              key: "request_id",
              title: "请求 ID",
              render: (x) => (
                <button className="font-mono text-xs text-brand">{x.request_id}</button>
              ),
            },
            { key: "source", title: "来源" },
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
              { label: "操作者", value: selected.actor },
              { label: "动作", value: selected.action },
              {
                label: "目标",
                value: selected.target_type + (selected.target_id ? " · " + selected.target_id : ""),
              },
              { label: "结果", value: <Tag tone={resultTone(selected.result)}>{selected.result}</Tag> },
              { label: "北京时间（UTC+08:00）", value: fmtDateTime(selected.created_at, true) },
              {
                label: "UTC 时间",
                value: selected.created_at.replace("T", " ").slice(0, 19),
              },
              { label: "来源", value: selected.source },
              { label: "请求 ID", value: <span className="font-mono text-xs">{selected.request_id}</span> },
              {
                label: "关联任务",
                value: detail ? (
                  <button className="text-brand" onClick={() => openOp(detail.id)}>
                    {detail.type}（{detail.state}）
                  </button>
                ) : selected.target_id ? (
                  selected.target_id
                ) : (
                  "—"
                ),
              },
            ]}
          />
          <Banner className="mt-6" title="审计差异（已脱敏）" tone="neutral">
            {selected.diff && Object.keys(selected.diff).length
              ? JSON.stringify(selected.diff, null, 2)
              : "无差异内容"}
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
  const [tab, choose] = useState<"全局策略" | "操作审计" | "客户端安装包">(request ? "操作审计" : "全局策略");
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
