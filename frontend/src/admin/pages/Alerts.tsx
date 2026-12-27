import { useRouter, Link } from "../../lib/router";
import { useEffect, useState } from "react";
import { BellRing, ShieldAlert, Clock3, CircleCheck } from "lucide-react";
import { useConfig } from "../ConfigStore";
import { useSystemSettings } from "../../state/systemSettings";
import {
  Card,
  PageHeader,
  Button,
  DescList,
  SearchInput,
  Textarea,
  Field,
} from "../../ds/primitives";
import { Drawer, useToast } from "../../ds/overlay";
import { Tag, severityMeta, type Severity } from "../../ds/status";
import { Banner } from "../../ds/feedback";
import { DataTable, FilterBar } from "../../ds/table";
import { useOps } from "../../state/ops";
import { fmtDateTime, fmtRelative, TZ_LABEL, requestFailureMessage } from "../../lib/format";
import type { ApiAlert } from "../../api/types";
import { getAlert } from "../../api/admin";

const stateLabels: Record<string, string> = {
  open: "待确认",
  acknowledged: "已确认",
  processing: "处理中",
  resolved: "已解决",
  reopened: "重新打开",
};
const stateTone = (state: string) =>
  state === "resolved" ? "ok" : state === "reopened" ? "bad" : state === "open" ? "warn" : "brand";

const levelMeta = (level: string) => {
  const sev = (
    level === "critical" || level === "warning" || level === "info" ? level : "info"
  ) as Severity;
  return severityMeta[sev];
};

export default function Alerts() {
  const { path, navigate } = useRouter();
  const initialId = new URLSearchParams(path.split("?")[1]).get("id");
  const { alerts, alertsLoading, alertsError, refreshAlerts, acknowledgeAlert, resolveAlert_ } =
    useConfig();
  const settings = useSystemSettings();
  const { openOp, openedId } = useOps();
  const toast = useToast();
  const [level, setLevel] = useState("");
  const [state, setState] = useState("");
  const [q, setQ] = useState("");
  const [id, show] = useState(initialId || "");
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  const [linkedAlert, setLinkedAlert] = useState<ApiAlert | null>(null);
  const [linkedMissing, setLinkedMissing] = useState(false);

  useEffect(() => {
    if (initialId) show(initialId);
  }, [initialId]);

  useEffect(() => {
    if (!initialId) {
      setLinkedAlert(null);
      setLinkedMissing(false);
      return;
    }
    let cancelled = false;
    setLinkedMissing(false);
    getAlert(initialId)
      .then((result) => {
        if (!cancelled) setLinkedAlert(result.alert);
      })
      .catch(() => {
        if (!cancelled) {
          setLinkedAlert(null);
          setLinkedMissing(true);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [initialId]);

  const sourceAlerts =
    linkedAlert && !alerts.some((item) => item.id === linkedAlert.id)
      ? [linkedAlert, ...alerts]
      : alerts;
  const list = sourceAlerts.filter(
    (a) =>
      (!level || a.level === level) &&
      (!state || a.state === state) &&
      (a.title + a.summary + a.code).toLowerCase().includes(q.trim().toLowerCase()),
  );
  const a = sourceAlerts.find((x) => x.id === id);
  const cards = [
    { name: "待确认", key: "open", icon: BellRing },
    { name: "严重", key: "level", icon: ShieldAlert },
    { name: "处理中", key: "processing", icon: Clock3 },
    { name: "已解决", key: "resolved", icon: CircleCheck },
  ];
  const reset = () => {
    setLevel("");
    setState("");
    setQ("");
  };
  const open = (x: ApiAlert) => {
    show(x.id);
    setNote("");
  };
  const doAck = async () => {
    if (!a || busy) return;
    setBusy(true);
    try {
      await acknowledgeAlert(a.id);
    } catch (cause) {
      toast({
        tone: "bad",
        title: "确认告警失败",
        desc: requestFailureMessage(cause, "请稍后重试"),
      });
    } finally {
      setBusy(false);
    }
  };
  const doResolve = async () => {
    if (!a || busy) return;
    setBusy(true);
    try {
      await resolveAlert_(a.id, note.trim());
      setNote("");
    } catch (cause) {
      toast({
        tone: "bad",
        title: "标记已解决失败",
        desc: requestFailureMessage(cause, "请稍后重试"),
      });
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader
        title="告警中心"
        desc="仅站内告警 · 按故障指纹合并，按最近检测时间排序"
        meta={<span className="text-xs text-ink-2">{TZ_LABEL}</span>}
      />
      <div className="mb-4 grid grid-cols-2 gap-4 lg:grid-cols-4">
        {cards.map(({ name, key, icon: Icon }) => (
          <Card key={name}>
            <button
              className="flex w-full items-center justify-between rounded-lg p-4 text-left hover:bg-subtle"
              onClick={() => {
                reset();
                if (key === "level") setLevel("critical");
                else if (key === "open") setState("open");
                else if (key === "processing") setState("processing");
                else setState("resolved");
              }}
            >
              <span className="text-sm text-ink-2">
                {name}
                <strong className="mt-1 block text-2xl font-semibold text-ink">
                  {alertsLoading
                    ? "—"
                    : sourceAlerts.filter((x) =>
                        key === "level" ? x.level === "critical" : x.state === key,
                      ).length}
                </strong>
              </span>
              <span className="grid size-10 place-items-center rounded-lg bg-brand-soft text-brand">
                <Icon size={20} />
              </span>
            </button>
          </Card>
        ))}
      </div>
      {alertsError && (
        <Banner tone="bad" title="告警读取失败" className="mb-4">
          {alertsError} ·{" "}
          <button className="underline" onClick={() => void refreshAlerts()}>
            重试
          </button>
        </Banner>
      )}
      {linkedMissing && (
        <Banner tone="warn" title="告警记录不存在" className="mb-4">
          对应告警记录不存在或已被清理，仅保留通知历史。
        </Banner>
      )}
      <Card>
        <FilterBar>
          <SearchInput placeholder="搜索告警内容" value={q} onChange={setQ} />
          <select
            className="h-9 rounded-md border border-line bg-surface px-2 text-sm"
            value={level}
            onChange={(e) => setLevel(e.target.value)}
            aria-label="全部级别"
          >
            <option value="">全部级别</option>
            <option value="critical">严重</option>
            <option value="warning">警告</option>
            <option value="info">提示</option>
          </select>
          <select
            className="h-9 rounded-md border border-line bg-surface px-2 text-sm"
            value={state}
            onChange={(e) => setState(e.target.value)}
            aria-label="全部状态"
          >
            <option value="">全部状态</option>
            {Object.entries(stateLabels).map(([key, label]) => (
              <option key={key} value={key}>
                {label}
              </option>
            ))}
          </select>
          <Button variant="ghost" onClick={reset}>
            重置
          </Button>
        </FilterBar>
        <DataTable
          key={[level, state, q].join("|")}
          rows={list}
          state={alertsLoading ? "loading" : "ready"}
          onRetry={() => void refreshAlerts()}
          rowKey={(x) => x.id}
          onRowClick={open}
          pageSize={10}
          columns={[
            {
              key: "level",
              title: "级别",
              render: (x) => {
                const m = levelMeta(x.level);
                return <Tag tone={m.tone}>{m.label}</Tag>;
              },
            },
            {
              key: "title",
              title: "告警",
              render: (x) => (
                <button className="text-left font-medium hover:text-brand">
                  {x.title || x.code}
                  {x.summary && (
                    <span className="block max-w-[38ch] truncate text-xs font-normal text-ink-3">
                      {x.summary}
                    </span>
                  )}
                </button>
              ),
            },
            {
              key: "state",
              title: "状态",
              render: (x) => <Tag tone={stateTone(x.state)}>{stateLabels[x.state] ?? x.state}</Tag>,
            },
            {
              key: "created",
              title: "首次检测",
              sortValue: (x) => x.created_at,
              render: (x) => fmtDateTime(x.created_at),
            },
            {
              key: "last",
              title: "最近检测",
              sortValue: (x) => x.last_seen_at,
              render: (x) => fmtDateTime(x.last_seen_at),
            },
            { key: "count", title: "检测命中", sortValue: (x) => x.count },
            {
              key: "op",
              title: "操作",
              render: () => <button className="text-brand">详情</button>,
            },
          ]}
        />
      </Card>
      <p className="mt-4 text-xs text-ink-2">
        证书 / CA 到期提醒：{settings.cert_expiry_warn_days.join("、")} 天 · 账号到期提醒：
        {settings.account_expiry_warn_days} 天 · 登录锁定阈值：{settings.login_limit} 次 /{" "}
        {settings.login_lock_minutes} 分钟 ·{" "}
        {settings.traffic_alert_enabled
          ? `异常流量告警：超过基线 ${settings.traffic_alert_baseline_multiplier} 倍且 ≥ ${settings.traffic_alert_min_rate_mbps} Mbps${settings.traffic_alert_max_rate_mbps > 0 ? ` · 上限 ${settings.traffic_alert_max_rate_mbps} Mbps` : ""}`
          : "异常流量告警：已关闭"}
        （均可在系统管理 → 全局策略调整）
      </p>
      {a && (
        <Drawer
          open={!openedId}
          onClose={() => (initialId ? navigate("/admin/alerts") : show(""))}
          title={a.title || a.code}
          subtitle={
            <div className="flex gap-2">
              <Tag tone={levelMeta(a.level).tone}>{levelMeta(a.level).label}</Tag>
              <Tag tone={stateTone(a.state)}>{stateLabels[a.state] ?? a.state}</Tag>
            </div>
          }
          footer={
            <>
              {["open", "reopened"].includes(a.state) ? (
                <Button variant="primary" loading={busy} onClick={doAck}>
                  确认告警
                </Button>
              ) : null}
              {a.state !== "resolved" ? (
                <Button loading={busy} onClick={doResolve}>
                  标记已解决
                </Button>
              ) : null}
            </>
          }
        >
          <div className="space-y-5">
            <p className="text-sm leading-6 text-ink">{a.summary || "（无摘要）"}</p>
            {a.action && (
              <Link to={a.action.to} className="inline-flex">
                <Button variant="primary" size="sm">
                  {a.action.label}
                </Button>
              </Link>
            )}
            <DescList
              cols={1}
              items={[
                { label: "告警编码", value: <span className="font-mono text-xs">{a.code}</span> },
                { label: "级别", value: levelMeta(a.level).label },
                { label: "状态", value: stateLabels[a.state] ?? a.state },
                { label: "检测命中", value: String(a.count) + " 次" },
                { label: "首次检测", value: fmtDateTime(a.created_at, true) },
                {
                  label: "最近检测",
                  value:
                    fmtDateTime(a.last_seen_at, true) + "（" + fmtRelative(a.last_seen_at) + "）",
                },
              ]}
            />
            {a.detail && Object.keys(a.detail).length > 0 && (
              <details className="text-xs">
                <summary className="cursor-pointer text-ink-2">技术详情</summary>
                <pre className="mt-2 overflow-x-auto rounded-md border border-line bg-subtle p-3 text-xs">
                  {JSON.stringify(a.detail, null, 2)}
                </pre>
              </details>
            )}
            {a.state !== "resolved" && (
              <Field label="解决备注（可选）">
                <Textarea
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  rows={2}
                  maxLength={200}
                />
              </Field>
            )}
            <p className="text-xs text-ink-2">
              告警关联对象的处理入口请前往对应管理页面；确认与解决操作均记录审计。
            </p>
          </div>
        </Drawer>
      )}
    </>
  );
}
