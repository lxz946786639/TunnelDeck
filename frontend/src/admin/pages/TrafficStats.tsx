import { useState } from "react";
import { ArrowUp, ArrowDown, Clock3, Activity, ChevronLeft, ChevronRight } from "lucide-react";
import { Card, CardHeader, Input, Segmented, Button, IconButton } from "../../ds/primitives";
import { Bytes } from "../../ds/status";
import { EmptyState, Banner } from "../../ds/feedback";
import { fmtDuration, fmtDateTime, fmtBytes, fmtExactBytes, TZ_LABEL } from "../../lib/format";
import { bounds, dateAt, day, portion, type VpnRow } from "../vpn";

type Rank = { name: string; total: number; count: number };
function rank(map: Map<string, Rank>, id: string, name: string, traffic: number) {
  if (!id) return;
  const prev = map.get(id);
  map.set(id, { name, count: (prev?.count ?? 0) + 1, total: (prev?.total ?? 0) + traffic });
}
function Ranking({ title, map }: { title: string; map: Map<string, Rank> }) {
  const sorted = [...map.values()].sort((a, b) => b.total - a.total).slice(0, 5);
  return (
    <Card>
      <CardHeader
        title={title}
        extra={<span className="text-xs text-ink-3">总流量 · 前 5 名</span>}
      />
      {!sorted.length ? (
        <EmptyState compact />
      ) : (
        <ol className="divide-y divide-line px-5">
          {sorted.map((r, i) => (
            <li key={i} className="flex items-center gap-3 py-3 text-sm">
              <span className="grid size-6 place-items-center rounded bg-brand-soft font-medium text-brand">
                {i + 1}
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-3">
                  <span className="truncate font-medium">{r.name}</span>
                  <span className="ml-auto text-xs text-ink-3">{r.count} 条会话</span>
                  <Bytes value={r.total} />
                </div>
                <div className="mt-2 h-1 overflow-hidden rounded bg-unk-soft">
                  <div
                    className="h-full rounded bg-brand"
                    style={{ width: `${(r.total / Math.max(1, sorted[0].total)) * 100}%` }}
                  />
                </div>
              </div>
            </li>
          ))}
        </ol>
      )}
    </Card>
  );
}
export default function TrafficStats({
  rows,
  sample,
  owner,
  asset,
}: {
  rows: VpnRow[];
  sample: string;
  owner: (c: VpnRow) => string;
  asset: (c: VpnRow) => string;
}) {
  const cutoff = Date.parse(sample),
    today = dateAt(Date.now());
  const [period, setPeriod] = useState("周"),
    [anchor, setAnchor] = useState(today),
    [from, setFrom] = useState(dateAt(cutoff - day * 6)),
    [to, setTo] = useState(today),
    [hover, focus] = useState<number | null>(null);
  const [start, end] = bounds(period, anchor, from, to);
  const valid = end > start && end - start <= 366 * day && end <= bounds("日", today, "", "")[1];
  const length = end - start,
    step =
      length === day ? day / 24 : length <= 31 * day ? day : Math.ceil(length / day / 31) * day;
  const series = Array.from({ length: valid ? Math.ceil(length / step) : 0 }, (_, i) => {
    const t = start + i * step,
      until = Math.min(end, t + step);
    let up = 0,
      down = 0;
    for (const c of rows) {
      const part = portion(c, t, until, cutoff);
      if (part) {
        up += part.up;
        down += part.down;
      }
    }
    const label =
      step < day ? fmtDateTime(new Date(t).toISOString()).slice(11) : dateAt(t).slice(5);
    return {
      t,
      up,
      down,
      label,
      range: step <= day ? label : label + " 至 " + dateAt(until - 1).slice(5),
    };
  });
  const byUser = new Map<string, Rank>(),
    byCertificateAsset = new Map<string, Rank>();
  let up = 0,
    down = 0,
    count = 0,
    duration = 0,
    unknown = 0;
  for (const c of rows) {
    const part = portion(c, start, end, cutoff);
    if (!part) continue;
    count++;
    up += part.up;
    down += part.down;
    duration += part.duration;
    if (!c.userId || !c.certificateId) {
      unknown++;
      continue;
    }
    rank(byUser, c.userId, owner(c), part.up + part.down);
    rank(byCertificateAsset, c.certificateId, asset(c) + " · " + owner(c), part.up + part.down);
  }
  const max = Math.max(1, ...series.map((d) => Math.max(d.up, d.down)));
  const selected = hover === null ? null : series[hover];
  const summary = [
    { title: "上传总量", icon: ArrowUp, value: <Bytes value={up} /> },
    { title: "下载总量", icon: ArrowDown, value: <Bytes value={down} /> },
    { title: "会话数", icon: Activity, value: count },
    { title: "平均时长", icon: Clock3, value: fmtDuration(Math.round(duration / count / 1000)) },
  ];
  return (
    <>
      <Card className="flex flex-wrap items-center gap-3 p-4">
        <Segmented
          options={["日", "周", "月", "自定义"].map((key) => ({ key, label: key }))}
          value={period}
          onChange={(v) => {
            setAnchor(today);
            setPeriod(v);
            focus(null);
          }}
        />
        {period === "自定义" ? (
          <>
            <Input
              aria-label="统计开始日期"
              type="date"
              max={today}
              className="!w-40"
              value={from}
              onChange={(e) => setFrom(e.target.value)}
            />
            至
            <Input
              aria-label="统计结束日期"
              type="date"
              max={today}
              className="!w-40"
              value={to}
              onChange={(e) => setTo(e.target.value)}
            />
          </>
        ) : (
          <div className="flex items-center gap-1 text-sm">
            <IconButton label={"上一" + period} onClick={() => setAnchor(dateAt(start - 1))}>
              <ChevronLeft size={16} />
            </IconButton>
            {dateAt(start)}
            {length > day && " 至 " + dateAt(end - 1)}
            <IconButton
              label={"下一" + period}
              disabled={dateAt(end) > today}
              onClick={() => setAnchor(dateAt(end))}
            >
              <ChevronRight size={16} />
            </IconButton>
            {anchor !== today && (
              <Button variant="link" onClick={() => setAnchor(today)}>
                回到本期
              </Button>
            )}
          </div>
        )}
        <span className="ml-auto text-xs text-ink-2">
          {TZ_LABEL} · 截至 {fmtDateTime(sample, true)}
        </span>
      </Card>
      {!valid ? (
        <Banner tone="warn">
          请选择有效日期，结束日期不得早于开始日期或晚于今天，范围最多 366 天。
        </Banner>
      ) : !count ? (
        <Card>
          <EmptyState title="该时段暂无会话" desc="请选择其他统计时间范围。" />
        </Card>
      ) : (
        <>
          <div className="grid grid-cols-2 gap-4 xl:grid-cols-4">
            {summary.map(({ title, icon: Icon, value }) => (
              <Card key={title} className="p-5">
                <div className="mb-2 flex items-center justify-between text-sm text-ink-2">
                  {title}
                  <Icon className="text-brand" size={17} />
                </div>
                <p className="text-[23px] font-semibold">{value}</p>
              </Card>
            ))}
          </div>
          <Card>
            <CardHeader
              title="流量趋势"
              desc={
                step < day
                  ? "按小时汇总"
                  : step === day
                    ? "按自然日汇总"
                    : `每 ${step / day} 天汇总`
              }
              extra={
                <div className="flex items-center gap-2 text-xs text-ink-2">
                  <span className="size-2 rounded-sm bg-brand" />
                  上传
                  <span className="ml-3 size-2 rounded-sm bg-sky-400" />
                  下载
                </div>
              }
            />
            <div className="relative mt-6 mr-7 mb-12 ml-24 h-48" onMouseLeave={() => focus(null)}>
              {[0, 1, 2, 3, 4].map((i) => (
                <div
                  key={i}
                  className="absolute w-full border-t border-dashed border-line"
                  style={{ bottom: `${i * 25}%` }}
                >
                  <span className="absolute right-full -translate-y-1/2 pr-4 text-xs whitespace-nowrap text-ink-3">
                    {fmtBytes(Math.round((i * max) / 4))}
                  </span>
                </div>
              ))}
              <div className="absolute inset-0 flex">
                {series.map((b, i) => (
                  <button
                    key={i}
                    className="relative flex h-full min-w-0 flex-1 items-end justify-center gap-[3%] hover:bg-brand-soft/50"
                    onClick={() => focus(i)}
                    onMouseEnter={() => focus(i)}
                    onFocus={() => focus(i)}
                    onBlur={() => focus(null)}
                    aria-label={b.range}
                  >
                    {[b.up, b.down].map((v, k) => (
                      <span
                        key={k}
                        className={
                          "w-[32%] max-w-9 rounded-t-sm " + (k ? "bg-sky-400" : "bg-brand")
                        }
                        style={{ height: `${(100 * v) / max}%` }}
                      />
                    ))}
                    {i % Math.ceil(series.length / 7) === 0 && (
                      <span className="absolute top-full mt-2 text-xs whitespace-nowrap text-ink-3">
                        {b.label}
                      </span>
                    )}
                  </button>
                ))}
              </div>
              {selected && (
                <div
                  className="pointer-events-none absolute top-1 rounded-md bg-ink px-3 py-2 text-xs leading-5 text-canvas"
                  style={hover! < series.length / 2 ? { right: 0 } : { left: 0 }}
                >
                  {selected.range}
                  <br />
                  {selected.t > cutoff ? (
                    "未采样"
                  ) : (
                    <>
                      上传 {fmtExactBytes(selected.up)}
                      <br />
                      下载 {fmtExactBytes(selected.down)}
                    </>
                  )}
                </div>
              )}
            </div>
          </Card>
          <div className="grid gap-4 lg:grid-cols-2">
            <Ranking title="用户排行" map={byUser} />
            <Ranking title="证书排行" map={byCertificateAsset} />
          </div>
        </>
      )}
      <p className="text-xs leading-6 text-ink-2">
        服务端视角：上传为服务端发送，下载为服务端接收。按北京时间自然日切分，周一为每周首日，自定义包含首尾两天。区间内有重叠的会话各计一次，平均时长仅计区间内时长，未结束会话截至最后采样。无明细采样的记录按会话时长占比切分。
        {valid && `待归属 ${unknown} 条，计入汇总但不参与排行。`}
      </p>
    </>
  );
}
