import { useState } from "react";
import { Card, PageHeader, Segmented, Select } from "../../ds/primitives";
import { Bytes, DemoBadge, Tag } from "../../ds/status";
import { EmptyState, ErrorState, LoadingBlock } from "../../ds/feedback";
import { DataTable } from "../../ds/table";
type Connection = ReturnType<typeof myConnections>[number];
import { TZ_LABEL, fmtDate, fmtDateTime, fmtDuration } from "../../lib/format";
import { useProtoState } from "../../state/proto";
import { useSession } from "../../state/session";
import { myConnections } from "../portalApi";
import { usePortal } from "../store";

export default function History() {
  const { session } = useSession();
  const { state, setState } = useProtoState();
  const { devices, stale, sample: at } = usePortal();
  const sample = Date.parse(at);
  const dur = (c: Connection) =>
    Math.round(
      ((c.endedAt ? new Date(c.endedAt).getTime() : sample) - new Date(c.startedAt).getTime()) /
        1000,
    );

  const [period, group] = useState<"日" | "周" | "月">("日");
  const trust = (c: Connection) =>
    c.fault
      ? "采样异常"
      : c.inferred
        ? "结束时间推断"
        : !c.endedAt && stale
          ? "采集过期"
          : "实测（演示）";

  const [range, setRange] = useState<"7d" | "30d" | "90d">("7d");
  const [dev, setDev] = useState("");

  const all = state === "empty" ? [] : myConnections(session!);
  const cutoff = Date.now() - parseInt(range) * 86400000;
  const rows = all.filter(
    (c) => new Date(c.startedAt).getTime() >= cutoff && (!dev || c.deviceId === dev),
  );
  const name = (id: string) => devices.find((d) => d.id === id)?.name ?? "—";
  const sumIn = rows.reduce((s, c) => s + c.bytesIn, 0);
  const sumOut = rows.reduce((s, c) => s + c.bytesOut, 0);
  const sumDur = rows.reduce((s, c) => s + dur(c), 0);

  const totals = new Map<string, number>();
  for (const c of rows) {
    const day = fmtDate(c.startedAt),
      date = new Date(day + "T00:00:00Z");
    date.setUTCDate(date.getUTCDate() - ((date.getUTCDay() + 6) % 7));
    const key =
      period === "日"
        ? day
        : period === "月"
          ? day.slice(0, 7)
          : date.toISOString().slice(0, 10) + " 起";
    totals.set(key, (totals.get(key) || 0) + c.bytesIn + c.bytesOut);
  }
  const peak = Math.max(1, ...totals.values());
  return (
    <>
      <PageHeader
        title="连接与流量"
        desc={`本人连接历史与流量统计。最后采集 ${fmtDateTime(new Date(sample).toISOString())}。时间为 ${TZ_LABEL}；流量单位为二进制（1 GiB = 1024 MiB）。`}
        meta={<DemoBadge />}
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
          aria-label="设备"
        >
          <option value="">全部设备</option>
          {devices.map((d) => (
            <option key={d.id} value={d.id}>
              {d.name}
            </option>
          ))}
        </Select>
      </div>

      {state === "loading" ? (
        <Card>
          <LoadingBlock rows={6} />
        </Card>
      ) : state === "error" ? (
        <Card>
          <ErrorState requestId="req-0b7e44d1" onRetry={() => setState("normal")} />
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
                onChange={group}
                options={(["日", "周", "月"] as const).map((key) => ({ key, label: "按" + key }))}
              />
            </div>
            <p className="my-3 text-xs text-ink-3">
              按会话开始时间归入自然日、周一开始的周或自然月，仅列有记录的区间。进行中会话统计至采样时间，异常值仅供参考。
            </p>
            <div className="max-h-64 space-y-3 overflow-auto">
              {Array.from(totals, ([date, n]) => (
                <div key={date} className="flex items-center gap-2 text-xs tabular-nums">
                  <span className="w-24 text-ink-2">{date}</span>
                  <span className="h-2 flex-1 rounded-full bg-subtle">
                    <span
                      className="block h-full rounded-full bg-brand"
                      style={{ width: (n / peak) * 100 + "%" }}
                    />
                  </span>
                  <span className="w-20 text-right">
                    <Bytes value={n} />
                  </span>
                </div>
              ))}
            </div>
          </Card>
          {/* 桌面表格 */}
          <Card className="hidden overflow-hidden sm:block">
            <DataTable<Connection>
              rows={rows}
              rowKey={(c) => c.id}
              pageSize={10}
              defaultSort={{ key: "start", dir: "desc" }}
              empty={<EmptyState compact title="所选范围内没有连接记录" />}
              columns={[
                { key: "device", title: "设备", render: (c) => name(c.deviceId) },
                {
                  key: "start",
                  title: "开始时间",
                  sortValue: (c) => c.startedAt,
                  render: (c) => fmtDateTime(c.startedAt, true),
                },
                {
                  key: "end",
                  title: "结束时间",
                  render: (c) =>
                    c.endedAt ? (
                      fmtDateTime(c.endedAt, true)
                    ) : stale ? (
                      <Tag tone="unk">状态未知</Tag>
                    ) : (
                      <Tag tone="ok">进行中</Tag>
                    ),
                },
                { key: "dur", title: "时长", sortValue: dur, render: (c) => fmtDuration(dur(c)) },
                { key: "confidence", title: "可信度", render: trust },
                {
                  key: "src",
                  title: "来源 / VPN IP",
                  render: (c) => (
                    <span className="font-mono text-[12px] text-ink-2">
                      {c.sourceAddr}
                      <br />
                      {c.vpn}
                    </span>
                  ),
                },
                {
                  key: "in",
                  title: "下行",
                  align: "right",
                  sortValue: (c) => c.bytesIn,
                  render: (c) => <Bytes value={c.bytesIn} />,
                },
                {
                  key: "out",
                  title: "上行",
                  align: "right",
                  sortValue: (c) => c.bytesOut,
                  render: (c) => <Bytes value={c.bytesOut} />,
                },
              ]}
            />
          </Card>

          {/* 手机列表 */}
          <div className="space-y-2 sm:hidden">
            {rows.length === 0 ? (
              <Card>
                <EmptyState compact title="所选范围内没有连接记录" />
              </Card>
            ) : (
              rows.map((c) => (
                <Card key={c.id} className="p-3">
                  <div className="flex items-center justify-between">
                    <p className="font-medium">{name(c.deviceId)}</p>
                    {c.endedAt ? (
                      <span className="text-xs text-ink-3">{fmtDuration(dur(c))}</span>
                    ) : stale ? (
                      <Tag tone="unk">状态未知</Tag>
                    ) : (
                      <Tag tone="ok">进行中</Tag>
                    )}
                  </div>
                  <p className="mt-1 text-xs text-ink-2">
                    {fmtDateTime(c.startedAt)} 至 {c.endedAt ? fmtDateTime(c.endedAt) : "采样时"} ·{" "}
                    {fmtDuration(dur(c))}
                  </p>
                  <p className="mt-1 text-xs text-ink-2">
                    来源 {c.sourceAddr} · VPN {c.vpn}
                  </p>
                  <p className="mt-1 text-xs text-ink-3">可信度 · {trust(c)}</p>
                  <p className="mt-1.5 text-sm text-ink-2">
                    ↓ <Bytes value={c.bytesIn} /> · ↑ <Bytes value={c.bytesOut} />
                  </p>
                </Card>
              ))
            )}
          </div>
        </>
      )}
    </>
  );
}
