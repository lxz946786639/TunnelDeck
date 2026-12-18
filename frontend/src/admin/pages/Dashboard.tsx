import { useState } from "react";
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
import { Freshness, Tag, DemoBadge, Bytes, OpStatusTag, severityMeta } from "../../ds/status";
import { LoadingBlock, EmptyState, ErrorState } from "../../ds/feedback";
import { Drawer } from "../../ds/overlay";
import { useConfig } from "../ConfigStore";
import { traffic24h } from "../../data/mock";
import { fmtDateTime, fmtExactBytes, fmtRelative, daysUntil, TZ_LABEL } from "../../lib/format";
import { useRouter, Link } from "../../lib/router";
import { useProtoState } from "../../state/proto";
import { useOps } from "../../state/ops";
import { expiring, useInventory } from "../Inventory";

function Traffic({ sample }: { sample: string }) {
  const [range, setRange] = useState("24"),
    [hover, setHover] = useState<number | null>(null);
  const data = traffic24h.slice(-Number(range)).map((t, i) => ({
    ...t,
    hour:
      fmtDateTime(
        new Date(Date.parse(sample) - (Number(range) - 1 - i) * 3600000).toISOString(),
      ).slice(11, 13) + ":00",
  }));
  const series = ["bytesIn", "bytesOut"] as const;
  const colors = ["#2862df", "#72b9ed"];
  const x = (i: number) => (i * 600) / (data.length - 1);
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
              { key: "24", label: "24 小时" },
              { key: "12", label: "12 小时" },
              { key: "6", label: "6 小时" },
            ]}
          />
        }
      />
      <div className="px-5 py-4">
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
                value={data.reduce((sum, d) => sum + d[s], 0)}
              />
            </span>
          ))}
        </div>
        <div className="relative ml-12 h-40" onMouseLeave={() => setHover(null)}>
          {[3, 2, 1, 0].map((v) => (
            <div
              key={v}
              className="absolute w-full border-t border-dashed border-line"
              style={{ top: ((3 - v) * 100) / 3 + "%" }}
            >
              <span className="absolute -left-12 -top-2.5 text-xs text-ink-3">{v} GiB</span>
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
              const line = data
                .map((d, i) => `${x(i)},${160 - (160 * d[s]) / (3 * 1024 ** 3)}`)
                .join(" ");
              return (
                <g key={s}>
                  {!k && <polygon points={`0,160 ${line} 600,160`} fill="url(#area)" />}
                  <polyline
                    points={line}
                    fill="none"
                    stroke={colors[k]}
                    strokeLinejoin="round"
                    strokeWidth="2.4"
                    vectorEffect="non-scaling-stroke"
                  />
                </g>
              );
            })}
          </svg>
          {data.map((d, i) => (
            <button
              key={i}
              className="absolute h-full hover:border-l hover:border-brand/50"
              style={{ left: `${(100 * i) / data.length}%`, width: `${100 / data.length}%` }}
              aria-label={d.hour}
              onMouseEnter={() => setHover(i)}
              onClick={() => setHover(i)}
              onFocus={() => setHover(i)}
            />
          ))}
          {hover !== null && data[hover] && (
            <div
              className="pointer-events-none absolute top-1 z-10 rounded-md bg-ink p-3 text-xs text-white"
              style={hover < data.length / 2 ? { right: 0 } : { left: 0 }}
            >
              {data[hover].hour}
              <br />
              下行 {fmtExactBytes(data[hover].bytesIn)}
              <br />
              上行 {fmtExactBytes(data[hover].bytesOut)}
            </div>
          )}
        </div>
        <div className="mt-2 ml-12 flex justify-between text-xs text-ink-3">
          {data
            .filter((_, i) => i % Math.ceil(data.length / 5) === 0 || i === data.length - 1)
            .map((d) => (
              <span key={d.hour}>{d.hour}</span>
            ))}
        </div>
      </div>
    </Card>
  );
}
export default function Dashboard() {
  const { navigate } = useRouter(),
    { state, setState } = useProtoState(),
    { ops, openOp } = useOps();
  const { devices, users, online, stale, sample, refresh } = useInventory();
  const [panel, setPanel] = useState("");
  const { alerts, failed: recovery } = useConfig();
  const maintenance = ops.find((o) => ["恢复", "重启"].includes(o.category));
  const live = devices.filter((d) => online(d) === "在线"),
    due = devices.filter(expiring).sort((a, b) => a.notAfter.localeCompare(b.notAfter)),
    open = alerts.filter((a) => ["待确认", "重新打开"].includes(a.status)),
    failed = ops.filter((o) =>
      ["failed", "partially_failed", "manual_recovery_required"].includes(o.status),
    );
  const cards = [
    { label: "在线设备", n: stale ? "未知" : live.length, icon: MonitorSmartphone },
    { label: "在线用户", n: stale ? "未知" : new Set(live.map((d) => d.userId)).size, icon: Users },
    { label: "即将到期证书", n: due.length, icon: FileBadge },
    { label: "未处理告警", n: open.length, icon: Bell },
  ];
  const alertsList = open.map((a) => (
    <Link
      to={"/admin/alerts?id=" + encodeURIComponent(a.id)}
      className="flex items-start gap-3 px-4 py-3 hover:bg-subtle"
      key={a.id}
    >
      <Tag tone={severityMeta[a.severity].tone}>{severityMeta[a.severity].label}</Tag>
      <div className="text-sm">
        {a.title}
        <p className="mt-1 text-xs text-ink-3">
          {a.source} · {fmtDateTime(a.firstAt)}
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
            <DemoBadge />
            <span className="text-xs text-ink-2">{TZ_LABEL}</span>
            {["normal", "stale"].includes(state) && <Freshness at={sample} forceStale={stale} />}
          </>
        }
        actions={
          <>
            <Button
              icon={<RefreshCw size={15} />}
              onClick={() => {
                refresh();
                setState("normal");
              }}
            >
              刷新演示数据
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
      {state === "loading" ? (
        <Card>
          <LoadingBlock rows={8} />
        </Card>
      ) : state === "error" ? (
        <Card>
          <ErrorState onRetry={() => setState("normal")} />
        </Card>
      ) : state === "empty" ? (
        <Card>
          <EmptyState />
        </Card>
      ) : (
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
                            ? "/admin/devices?due=1"
                            : (i === 0 ? "/admin/devices" : "/admin/users") +
                                (stale ? "" : "?online=1"),
                        )
                  }
                >
                  <div>
                    <p className="text-sm text-ink-2">{label}</p>
                    <div className="mt-1 text-[28px] font-semibold leading-9">
                      {n}
                      <small className="ml-2 text-xs font-normal text-ink-3">
                        {i === 2
                          ? "30 天内"
                          : i === 3
                            ? "待确认"
                            : stale
                              ? "采集过期"
                              : i
                                ? "人"
                                : "台"}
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
            {stale ? (
              <Card className="lg:col-span-2">
                <CardHeader title="流量趋势" />
                <EmptyState
                  title="流量未知"
                  desc={`最后采集 ${fmtDateTime(sample, true)}，数据已过期`}
                />
              </Card>
            ) : (
              <Traffic sample={sample} />
            )}
            <Card>
              <CardHeader title="服务健康" extra={<DemoBadge />} />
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
                    {i === 0 && (recovery || maintenance?.status === "manual_recovery_required") ? (
                      <Tag tone="bad">需人工恢复</Tag>
                    ) : i === 0 && maintenance?.status === "failed" ? (
                      <Tag tone="bad">核验失败</Tag>
                    ) : i === 0 && ["queued", "running"].includes(maintenance?.status || "") ? (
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
          <div className="grid gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader
                title="未处理告警"
                extra={
                  <Button variant="link" onClick={() => navigate("/admin/alerts")}>
                    查看全部
                  </Button>
                }
              />
              <div className="divide-y divide-line">
                {alertsList.length ? alertsList : <EmptyState compact title="暂无未处理告警" />}
              </div>
            </Card>
            <Card>
              <CardHeader title="异常任务" extra={<Tag>{failed.length} 项</Tag>} />
              <div className="divide-y divide-line">
                {failed.map((o) => (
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
              </div>
            </Card>
          </div>
          <Card>
            <CardHeader title="即将到期证书" desc="未来 30 天 · 仅统计新平台 PKI" />
            {due.length ? (
              due.map((d) => (
                <Link
                  key={d.id}
                  to={"/admin/devices?id=" + d.id + "&cert=1"}
                  className="flex flex-wrap items-center justify-between gap-3 border-t border-line px-4 py-3 text-sm hover:bg-subtle"
                >
                  <span>
                    {users.find((u) => u.id === d.userId)?.login} · {d.name}
                  </span>
                  <span className="font-mono">{d.certCN}</span>
                  {fmtDateTime(d.notAfter)}
                  <Tag tone="warn">剩余 {daysUntil(d.notAfter)} 天</Tag>
                  <ArrowUpRight size={15} />
                </Link>
              ))
            ) : (
              <EmptyState compact />
            )}
          </Card>
        </div>
      )}
      <Drawer open={!!panel} title={panel} onClose={() => setPanel("")}>
        {alertsList}
      </Drawer>
    </>
  );
}
