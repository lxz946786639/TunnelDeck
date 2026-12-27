import { useEffect, useRef, useState } from "react";
import {
  Activity,
  ArrowDown,
  ArrowUp,
  ArrowUpRight,
  Bell,
  Database,
  FileBadge,
  MonitorSmartphone,
  RefreshCw,
  Server,
  UserPlus,
  Users,
} from "lucide-react";
import { Button, Card, CardHeader, PageHeader, Segmented } from "../../ds/primitives";
import { Freshness, Tag, Bytes, OpStatusTag, severityMeta, type Severity } from "../../ds/status";
import { LoadingBlock, EmptyState, ErrorState } from "../../ds/feedback";
import { Drawer } from "../../ds/overlay";
import { useConfig } from "../ConfigStore";
import { trafficSummary, trafficSeries, trafficRanks, listOperations } from "../../api/admin";
import {
  fmtBytes,
  fmtDateTime,
  fmtExactBytes,
  fmtRelative,
  remainingValidity,
  TZ_LABEL,
  requestFailureMessage,
} from "../../lib/format";
import { useRouter, Link } from "../../lib/router";
import { useOps } from "../../state/ops";
import { useInventory, dueSoon } from "../Inventory";
import type { ApiTrafficPoint, ApiTrafficRank, ApiTrafficSummary } from "../../api/types";
import { startVisiblePolling } from "../../lib/requests";

type Window = "day" | "week" | "month";
type RankMode = "certificate" | "user";

// 工作台统计（流量趋势/排行）在页面可见时每 30 秒自动刷新。
const DASHBOARD_POLL_INTERVAL_MS = 30_000;

const hourLabel = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai",
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});
const dayLabel = new Intl.DateTimeFormat("zh-CN", {
  timeZone: "Asia/Shanghai",
  month: "2-digit",
  day: "2-digit",
});

function Traffic({ refreshKey }: { refreshKey: number }) {
  const [range, setRange] = useState<Window>("day");
  const [hover, setHover] = useState<number | null>(null);
  const [points, setPoints] = useState<ApiTrafficPoint[] | null>(null);
  const [summary, setSummary] = useState<ApiTrafficSummary | null>(null);
  const [error, setError] = useState("");
  const [retryKey, setRetryKey] = useState(0);

  useEffect(() => {
    let alive = true;
    setError("");
    Promise.all([trafficSeries(range), trafficSummary(range)])
      .then(([series, sum]) => {
        if (!alive) return;
        setPoints(series.items);
        setSummary(sum.summary);
      })
      .catch((cause) => {
        if (alive) setError(requestFailureMessage(cause, "流量数据读取失败"));
      });
    return () => {
      alive = false;
    };
  }, [range, refreshKey, retryKey]);

  const data = points ?? [];
  const max = Math.max(1, ...data.map((d) => Math.max(d.bytes_in, d.bytes_out)));
  const series = ["bytes_in", "bytes_out"] as const;
  const colors = ["#2862df", "#72b9ed"];
  const x = (i: number) => (data.length <= 1 ? 300 : (i * 600) / (data.length - 1));
  const label = (at: string) => (range === "day" ? hourLabel : dayLabel).format(new Date(at));
  const hasTraffic = !!summary && (summary.bytes_in > 0 || summary.bytes_out > 0);
  return (
    <Card className="min-w-0 lg:col-span-2">
      <CardHeader
        title="流量趋势"
        extra={
          <Segmented
            value={range}
            onChange={(v) => {
              setRange(v);
              setHover(null);
            }}
            options={[
              { key: "day", label: "今日" },
              { key: "week", label: "本周" },
              { key: "month", label: "本月" },
            ]}
          />
        }
      />
      <div className="px-5 py-4">
        {error ? (
          <ErrorState
            title="流量数据不可用"
            desc={error}
            onRetry={() => setRetryKey((key) => key + 1)}
          />
        ) : points === null ? (
          <LoadingBlock rows={5} />
        ) : !hasTraffic ? (
          <EmptyState
            compact
            title="该时段暂无流量数据"
            desc="统计范围按北京时间自然日、自然周或自然月计算。"
          />
        ) : (
          <>
            <div className="mb-5 flex flex-wrap gap-5 text-sm">
              {series.map((s, i) => (
                <span key={s} className="flex items-center gap-1.5 text-ink-2">
                  {i ? (
                    <ArrowUp size={15} color={colors[i]} />
                  ) : (
                    <ArrowDown size={15} color={colors[i]} />
                  )}
                  {i ? "上行" : "下行"}{" "}
                  <Bytes
                    className="font-semibold text-ink"
                    value={summary ? (i ? summary.bytes_out : summary.bytes_in) : undefined}
                  />
                </span>
              ))}
              {summary && <span className="text-ink-2">会话 {summary.sessions} 次</span>}
            </div>
            <div className="relative ml-12 h-40" onMouseLeave={() => setHover(null)}>
              {[3, 2, 1, 0].map((v) => (
                <div
                  key={v}
                  className="absolute w-full border-t border-dashed border-line"
                  style={{ top: ((3 - v) * 100) / 3 + "%" }}
                >
                  <span className="absolute -left-12 -top-2.5 text-xs text-ink-3">
                    {fmtBytes((max * v) / 3)}
                  </span>
                </div>
              ))}
              <svg
                viewBox="0 0 600 160"
                preserveAspectRatio="none"
                className="absolute inset-0 h-full w-full"
              >
                <defs>
                  <linearGradient id="area" x2="0" y2="1">
                    <stop stopColor="#4783ef" stopOpacity=".22" />
                    <stop offset="1" stopColor="#4783ef" stopOpacity=".02" />
                  </linearGradient>
                </defs>
                {series.map((s, k) => {
                  const line = data.map((d, i) => `${x(i)},${160 - (160 * d[s]) / max}`).join(" ");
                  return (
                    <g key={s}>
                      {!k && data.length > 1 && (
                        <polygon points={`0,160 ${line} 600,160`} fill="url(#area)" />
                      )}
                      <polyline
                        points={line}
                        fill="none"
                        stroke={colors[k]}
                        strokeLinejoin="round"
                        strokeWidth="2.4"
                        vectorEffect="non-scaling-stroke"
                      />
                      {data.length === 1 && (
                        <circle
                          cx={x(0)}
                          cy={160 - (160 * data[0][s]) / max}
                          r="3"
                          fill={colors[k]}
                        />
                      )}
                    </g>
                  );
                })}
              </svg>
              {data.map((d, i) => (
                <button
                  key={i}
                  className="absolute h-full hover:border-l hover:border-brand/50"
                  style={{
                    left: data.length <= 1 ? "0" : `${(100 * i) / data.length}%`,
                    width: data.length <= 1 ? "100%" : `${100 / data.length}%`,
                  }}
                  aria-label={label(d.at)}
                  onMouseEnter={() => setHover(i)}
                  onClick={() => setHover(i)}
                  onFocus={() => setHover(i)}
                />
              ))}
              {hover !== null && data[hover] && (
                <div
                  className="pointer-events-none absolute top-1 z-10 rounded-md bg-ink p-3 text-xs text-canvas"
                  style={hover < data.length / 2 ? { right: 0 } : { left: 0 }}
                >
                  {label(data[hover].at)}
                  <br />
                  下行 {fmtExactBytes(data[hover].bytes_in)}
                  <br />
                  上行 {fmtExactBytes(data[hover].bytes_out)}
                </div>
              )}
            </div>
            <div className="mt-2 ml-12 flex justify-between text-xs text-ink-3">
              {data
                .filter(
                  (_, i) =>
                    i % Math.max(1, Math.ceil(data.length / 5)) === 0 || i === data.length - 1,
                )
                .map((d) => (
                  <span key={d.at}>{label(d.at)}</span>
                ))}
            </div>
            <p className="mt-3 text-xs text-ink-3">
              {TZ_LABEL} · {range === "day" ? "按小时汇总" : "按自然日汇总"}
            </p>
          </>
        )}
      </div>
    </Card>
  );
}

export default function Dashboard() {
  const { navigate } = useRouter();
  const { ops, openOp } = useOps();
  const { certificates, users, online, stale, sample, refresh } = useInventory();
  const [panel, setPanel] = useState("");
  const { alerts, alertsLoading, alertsError, refreshAlerts } = useConfig();
  const [ranks, setRanks] = useState<ApiTrafficRank[]>([]);
  const [rankMode, setRankMode] = useState<RankMode>("certificate");
  const [rankLoading, setRankLoading] = useState(true);
  const [rankError, setRankError] = useState("");
  const [refreshKey, setRefreshKey] = useState(0);
  const [maintenance, setMaintenance] = useState<string>("");
  const rankLoaded = useRef(false);

  useEffect(() => {
    let alive = true;
    // 仅首次加载显示骨架屏；后续轮询/切换维度保留旧数据，避免闪烁。
    if (!rankLoaded.current) setRankLoading(true);
    setRankError("");
    trafficRanks("day", rankMode, 5)
      .then((result) => {
        if (alive) {
          rankLoaded.current = true;
          setRanks(result.items);
        }
      })
      .catch((cause) => {
        if (alive) {
          setRanks([]);
          setRankError(requestFailureMessage(cause, "流量排行读取失败"));
        }
      })
      .finally(() => {
        if (alive) setRankLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [rankMode, refreshKey]);

  useEffect(() => {
    const stopPolling = startVisiblePolling(
      () => setRefreshKey((key) => key + 1),
      DASHBOARD_POLL_INTERVAL_MS,
    );
    return stopPolling;
  }, []);

  useEffect(() => {
    listOperations()
      .then((result) => {
        const m = result.items.find((o) => ["backup_create", "server_restart"].includes(o.type));
        setMaintenance(m?.state ?? "");
      })
      .catch(() => setMaintenance(""));
  }, [ops]);

  const live = certificates.filter((d) => online(d) === "在线");
  const due = certificates.filter((d) => dueSoon(d));

  const open = alerts
    .filter((a) => ["open", "reopened"].includes(a.state))
    .sort((a, b) => Date.parse(b.last_seen_at) - Date.parse(a.last_seen_at));
  const failed = ops
    .filter((o) => ["failed", "partially_failed", "manual_recovery_required"].includes(o.status))
    .sort((a, b) => Date.parse(b.updatedAt) - Date.parse(a.updatedAt));
  const cards = [
    { label: "在线证书", n: stale ? "未知" : live.length, icon: MonitorSmartphone },
    { label: "在线用户", n: stale ? "未知" : new Set(live.map((d) => d.userId)).size, icon: Users },
    { label: "即将到期证书", n: due.length, icon: FileBadge },
    { label: "未处理告警", n: alertsLoading ? "—" : open.length, icon: Bell },
  ];
  const levelMeta = (level: string) => {
    const sev = (
      level === "critical" || level === "warning" || level === "info" ? level : "info"
    ) as Severity;
    return severityMeta[sev];
  };
  const alertsList = open.map((a) => (
    <Link
      to={"/admin/alerts?id=" + encodeURIComponent(a.id)}
      className="flex items-start gap-3 px-4 py-3 hover:bg-subtle"
      key={a.id}
    >
      <Tag tone={levelMeta(a.level).tone}>{levelMeta(a.level).label}</Tag>
      <div className="text-sm">
        {a.title || a.code}
        <p className="mt-1 text-xs text-ink-3">
          {a.summary || a.target_type} · {fmtRelative(a.last_seen_at)}
        </p>
      </div>
    </Link>
  ));
  return (
    <>
      <PageHeader
        title="工作台"
        meta={
          <>
            <span className="text-xs text-ink-2">{TZ_LABEL}</span>
            <Freshness at={sample} forceStale={stale} />
          </>
        }
        actions={
          <>
            <Button
              icon={<RefreshCw size={15} />}
              onClick={() => {
                void refresh();
                void refreshAlerts();
                setRefreshKey((key) => key + 1);
              }}
            >
              刷新
            </Button>
            <Button icon={<Activity size={15} />} onClick={() => navigate("/admin/connections")}>
              查看在线连接
            </Button>
            <Button
              icon={<UserPlus size={15} />}
              variant="primary"
              onClick={() => navigate("/admin/users?new=1")}
            >
              创建用户
            </Button>
          </>
        }
      />
      {alertsError && (
        <Card className="mb-4 p-4">
          <ErrorState onRetry={() => void refreshAlerts()} />
        </Card>
      )}
      <div className="space-y-4">
        <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
          {cards.map(({ label, n, icon: Icon }, i) => (
            <Card key={label}>
              <button
                className="flex w-full items-center justify-between gap-2 rounded-lg p-3 sm:p-5 text-left hover:bg-subtle"
                onClick={() =>
                  i === 3
                    ? setPanel(label)
                    : navigate(
                        i === 2
                          ? "/admin/certificates?due=1"
                          : (i === 0 ? "/admin/certificates" : "/admin/users") +
                              (stale ? "" : "?online=1"),
                      )
                }
              >
                <div>
                  <p className="text-sm text-ink-2">{label}</p>
                  <div className="mt-1 text-[28px] font-semibold leading-9">
                    {n}
                    <small className="ml-2 text-xs font-normal text-ink-3">
                      {i === 2 ? "30 天内" : i === 3 ? "条" : stale ? "采集过期" : i ? "人" : "台"}
                    </small>
                  </div>
                </div>
                <span className="hidden size-10 shrink-0 place-items-center rounded-lg bg-brand-soft text-brand sm:grid">
                  <Icon size={21} />
                </span>
              </button>
            </Card>
          ))}
        </div>
        <div className="grid gap-4 lg:grid-cols-3">
          <Traffic refreshKey={refreshKey} />
          <Card>
            <CardHeader
              title="流量排行 · 今日 Top 5"
              extra={
                <Segmented
                  value={rankMode}
                  onChange={setRankMode}
                  options={[
                    { key: "user", label: "用户" },
                    { key: "certificate", label: "证书" },
                  ]}
                />
              }
            />
            <div className="divide-y divide-line px-4">
              {rankLoading ? (
                <div className="py-4">
                  <LoadingBlock rows={3} />
                </div>
              ) : rankError ? (
                <ErrorState
                  compact
                  title="流量排行读取失败"
                  desc={rankError}
                  onRetry={() => setRefreshKey((key) => key + 1)}
                />
              ) : ranks.length === 0 ? (
                <div className="py-4">
                  <EmptyState compact title="暂无流量数据" />
                </div>
              ) : (
                ranks.map((r) => (
                  <div key={r.key} className="flex items-center gap-3 py-3 text-sm">
                    <div className="min-w-0 flex-1">
                      <p className="truncate font-medium">{r.label}</p>
                      {r.subtitle && r.subtitle !== r.label && (
                        <p className="truncate text-xs text-ink-3">{r.subtitle}</p>
                      )}
                    </div>
                    <span className="whitespace-nowrap text-xs text-ink-2">
                      ↓ <Bytes value={r.bytes_in} /> · ↑ <Bytes value={r.bytes_out} />
                    </span>
                  </div>
                ))
              )}
            </div>
          </Card>
        </div>
        <div className="grid gap-4 lg:grid-cols-2">
          <Card>
            <CardHeader
              title="未处理告警"
              extra={
                <Button variant="link" onClick={() => navigate("/admin/alerts")}>
                  更多
                </Button>
              }
            />
            <div className="divide-y divide-line">
              {alertsList.length ? (
                alertsList.slice(0, 5)
              ) : (
                <EmptyState compact title="暂无未处理告警" />
              )}
            </div>
          </Card>
          <Card>
            <CardHeader
              title="异常任务"
              extra={
                <div className="flex items-center gap-2">
                  <Tag>{failed.length} 项</Tag>
                  <Button variant="link" onClick={() => navigate("/admin/ops?tab=tasks")}>
                    更多
                  </Button>
                </div>
              }
            />
            <div className="divide-y divide-line">
              {failed.slice(0, 5).map((o) => (
                <button
                  key={o.id}
                  className="flex w-full items-center justify-between gap-2 p-4 text-left text-sm hover:bg-subtle"
                  onClick={() => openOp(o.id)}
                >
                  <span>
                    {o.title}
                    <small className="mt-1 block text-xs text-ink-3">
                      {o.id} · {fmtRelative(o.updatedAt)}
                    </small>
                  </span>
                  <OpStatusTag status={o.status} />
                </button>
              ))}
              {!failed.length && <EmptyState compact title="暂无异常任务" />}
            </div>
          </Card>
        </div>
        <Card>
          <CardHeader title="即将到期证书" desc="未来 30 天 · 仅统计新平台 PKI" />
          {due.length ? (
            due.map((d) => (
              <Link
                key={d.id}
                to={"/admin/certificates?id=" + d.id + "&cert=1"}
                className="flex flex-wrap items-center justify-between gap-3 border-t border-line px-4 py-3 text-sm hover:bg-subtle"
              >
                <span>
                  {users.find((u) => u.id === d.userId)?.login} · {d.name}
                </span>
                <span className="font-mono">{d.certCN}</span>
                {fmtDateTime(d.notAfter)}
                <Tag tone="warn">{remainingValidity(d.notAfter)?.text ?? "已过期"}</Tag>
                <ArrowUpRight size={15} />
              </Link>
            ))
          ) : (
            <EmptyState compact />
          )}
        </Card>
        <Card>
          <CardHeader title="服务健康" />
          <div className="divide-y divide-line px-4">
            {[Server, Activity, Database].map((Icon, i) => (
              <div key={i} className="flex items-center gap-3 py-4">
                <Icon size={19} className="text-ink-2" />
                <div className="flex-1 font-medium">
                  {["OpenVPN", "控制代理", "PostgreSQL"][i]}
                  <p className="mt-1 text-xs font-normal text-ink-3">
                    最后采集 {fmtDateTime(sample, true)}
                  </p>
                </div>
                {i === 0 && maintenance === "manual_recovery_required" ? (
                  <Tag tone="bad">需人工恢复</Tag>
                ) : i === 0 && maintenance === "failed" ? (
                  <Tag tone="bad">核验失败</Tag>
                ) : i === 0 && ["queued", "running"].includes(maintenance) ? (
                  <Tag tone="brand">核验中</Tag>
                ) : stale ? (
                  <Tag tone="unk">未知 · 已过期</Tag>
                ) : (
                  <Tag tone="ok">健康</Tag>
                )}
              </div>
            ))}
          </div>
        </Card>
      </div>
      <Drawer open={!!panel} title={panel} onClose={() => setPanel("")}>
        {alertsList}
      </Drawer>
    </>
  );
}
