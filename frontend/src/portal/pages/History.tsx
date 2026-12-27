import { useMemo, useState } from "react";
import { Card, CardHeader, PageHeader, Segmented, Select } from "../../ds/primitives";
import { Bytes, OnlineBadge, Tag } from "../../ds/status";
import { EmptyState, ErrorState, LoadingBlock } from "../../ds/feedback";
import { DataTable } from "../../ds/table";
import { TZ_LABEL, fmtDate, fmtDateTime, fmtDuration } from "../../lib/format";
import { usePortal } from "../store";
import type { PortalConnection } from "../store";

export default function History() {
  const { certificates, sessions, stale, sample: at, error, refresh } = usePortal();
  const sample = Date.parse(at);
  const dur = (c: PortalConnection) =>
    Math.round(
      ((c.endedAt ? new Date(c.endedAt).getTime() : sample) - new Date(c.startedAt).getTime()) /
        1000,
    );

  const [period, setPeriod] = useState<"日" | "周" | "月">("日");
  const [range, setRange] = useState<"7d" | "30d" | "90d">("7d");
  const [dev, setDev] = useState("");

  const rows = useMemo(() => {
    const cutoff = Date.now() - parseInt(range) * 86400000;
    return sessions
      .filter((c) => new Date(c.startedAt).getTime() >= cutoff && (!dev || c.certificateId === dev))
      .sort((a, b) => (a.startedAt < b.startedAt ? 1 : -1));
  }, [sessions, range, dev]);

  const name = (id: string) => certificates.find((d) => d.id === id)?.name ?? "—";
  const sumIn = rows.reduce((s, c) => s + c.bytesIn, 0);
  const sumOut = rows.reduce((s, c) => s + c.bytesOut, 0);
  const sumDur = rows.reduce((s, c) => s + dur(c), 0);

  const totals = new Map<string, number>();
  for (const c of rows) {
    const day = fmtDate(c.startedAt);
    const date = new Date(day + "T00:00:00Z");
    date.setUTCDate(date.getUTCDate() - ((date.getUTCDay() + 6) % 7));
    const key =
      period === "日"
        ? day
        : period === "月"
          ? day.slice(0, 7)
          : date.toISOString().slice(0, 10) + " 起";
    totals.set(key, (totals.get(key) || 0) + c.bytesIn + c.bytesOut);
  }
  const buckets = Array.from(totals.entries()).sort((a, b) => (a[0] < b[0] ? 1 : -1));
  const peak = Math.max(1, ...totals.values());

  return (
    <>
      <PageHeader
        title="连接与流量"
        desc={
          sessions.length
            ? "本人连接历史与流量统计。最后采集 " +
              fmtDateTime(new Date(sample).toISOString()) +
              "。时间为 " +
              TZ_LABEL +
              "；流量单位为二进制（1 GiB = 1024 MiB）。"
            : "本人连接历史与流量统计。"
        }
      />

      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Segmented
          value={range}
          onChange={setRange}
          options={[
            { key: "7d", label: "近 7 天" },
            { key: "30d", label: "近 30 天" },
            { key: "90d", label: "近 90 天" },
          ]}
        />
        <Select
          className="w-40"
          value={dev}
          onChange={(e) => setDev(e.target.value)}
          aria-label="证书"
        >
          <option value="">全部证书</option>
          {certificates.map((d) => (
            <option key={d.id} value={d.id}>
              {d.name}
            </option>
          ))}
        </Select>
      </div>

      {stale ? (
        <Card>
          <LoadingBlock rows={6} />
        </Card>
      ) : error ? (
        <Card>
          <ErrorState onRetry={() => void refresh()} />
        </Card>
      ) : (
        <>
          <div className="mb-4 grid grid-cols-2 gap-3 lg:grid-cols-4">
            {[
              { l: "连接次数", v: <>{rows.length}</> },
              { l: "累计连接时长", v: <>{fmtDuration(sumDur)}</> },
              { l: "下行（接收）", v: <Bytes value={sumIn} /> },
              { l: "上行（发送）", v: <Bytes value={sumOut} /> },
            ].map((x) => (
              <Card key={x.l} className="p-4">
                <p className="text-xs text-ink-3">{x.l}</p>
                <p className="mt-1 text-lg font-semibold">{x.v}</p>
              </Card>
            ))}
          </div>

          <Card className="mb-4 p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-sm font-semibold">流量合计 · 上行与下行</h2>
              <Segmented
                value={period}
                onChange={setPeriod}
                options={(["日", "周", "月"] as const).map((key) => ({ key, label: "按" + key }))}
              />
            </div>
            <p className="my-3 text-xs text-ink-3">
              按会话开始时间归入自然日、周一开始的周或自然月，仅列有记录的区间。进行中会话按当前采集值统计。
            </p>
            {buckets.length === 0 ? (
              <EmptyState compact title="所选范围内暂无连接" />
            ) : (
              <ul className="space-y-2">
                {buckets.map(([key, value]) => (
                  <li key={key} className="flex items-center gap-3 text-sm">
                    <span className="w-28 shrink-0 font-mono text-xs text-ink-2">{key}</span>
                    <span className="h-2.5 flex-1 overflow-hidden rounded bg-unk-soft">
                      <span
                        className="block h-full rounded bg-brand"
                        style={{ width: Math.max(2, Math.round((value / peak) * 100)) + "%" }}
                      />
                    </span>
                    <span className="w-20 shrink-0 text-right text-xs tabular-nums">
                      <Bytes value={value} />
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </Card>

          <Card>
            <CardHeader title="连接记录" desc={"共 " + rows.length + " 条 · 按开始时间倒序"} />
            {rows.length === 0 ? (
              <div className="p-4">
                <EmptyState compact title="所选范围内暂无连接" />
              </div>
            ) : (
              <DataTable
                rows={rows}
                rowKey={(c) => c.id}
                pageSize={10}
                mobileCard={(c) => (
                  <div className="flex flex-col gap-2 px-4 py-3 text-sm">
                    <div className="flex items-center justify-between gap-2">
                      <span className="min-w-0 truncate font-medium text-ink">
                        {name(c.certificateId)}
                      </span>
                      <Tag tone={c.inferred ? "warn" : "neutral"}>
                        {c.inferred ? "结束时间推断" : !c.endedAt && stale ? "采集过期" : "实测"}
                      </Tag>
                    </div>
                    <div className="text-ink-2">
                      {fmtDateTime(c.startedAt)}
                      {c.endedAt ? (
                        <> 至 {fmtDateTime(c.endedAt)}</>
                      ) : stale ? (
                        " 至 未知"
                      ) : (
                        <>
                          {" "}
                          至 <OnlineBadge />
                        </>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-ink-3">
                      <span>时长 {fmtDuration(dur(c))}</span>
                      <span>来源 {c.sourceAddr || "—"}</span>
                      <span>VPN {c.vpn || "—"}</span>
                    </div>
                    <div className="text-ink-2">
                      ↓ <Bytes value={c.bytesIn} /> · ↑ <Bytes value={c.bytesOut} />
                    </div>
                  </div>
                )}
                columns={[
                  {
                    key: "certificate",
                    title: "证书",
                    render: (c) => name(c.certificateId),
                    sortValue: (c) => name(c.certificateId),
                  },
                  {
                    key: "started",
                    title: "开始时间",
                    render: (c) => fmtDateTime(c.startedAt),
                    sortValue: (c) => c.startedAt,
                  },
                  {
                    key: "ended",
                    title: "结束时间",
                    render: (c) =>
                      c.endedAt ? fmtDateTime(c.endedAt) : stale ? "未知" : <OnlineBadge />,
                    sortValue: (c) => c.endedAt || c.startedAt,
                  },
                  {
                    key: "duration",
                    title: "时长",
                    render: (c) => fmtDuration(dur(c)),
                    sortValue: (c) => dur(c),
                  },
                  { key: "source", title: "来源", render: (c) => c.sourceAddr || "—" },
                  { key: "vpn", title: "VPN 地址", render: (c) => c.vpn || "—" },
                  {
                    key: "bytes",
                    title: "↓ 下行 / ↑ 上行",
                    render: (c) => (
                      <span className="whitespace-nowrap text-xs">
                        <Bytes value={c.bytesIn} /> / <Bytes value={c.bytesOut} />
                      </span>
                    ),
                    sortValue: (c) => c.bytesIn + c.bytesOut,
                  },
                  {
                    key: "trust",
                    title: "数据来源",
                    render: (c) => (
                      <Tag tone={c.inferred ? "warn" : "neutral"}>
                        {c.inferred ? "结束时间推断" : !c.endedAt && stale ? "采集过期" : "实测"}
                      </Tag>
                    ),
                  },
                ]}
              />
            )}
          </Card>
        </>
      )}
    </>
  );
}
