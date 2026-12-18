import { useRouter, Link } from "../../lib/router";
import { useState } from "react";
import {
  Activity,
  ArrowDown,
  ArrowUp,
  MonitorSmartphone,
  RefreshCw,
  UserRound,
  UserRoundSearch,
  Info,
} from "lucide-react";
import { Button, Card, DescList, Input, PageHeader, SearchInput, Tabs } from "../../ds/primitives";
import { Banner, LoadingBlock, EmptyState } from "../../ds/feedback";
import { ConfirmDialog, Drawer } from "../../ds/overlay";
import { Bytes, DemoBadge, Freshness, OpStatusTag, Tag } from "../../ds/status";
import { DataTable, FilterBar, type Column } from "../../ds/table";
import { useProtoState } from "../../state/proto";
import { useOps } from "../../state/ops";
import { fmtBytes, fmtDateTime, fmtDuration, TZ_LABEL } from "../../lib/format";
import { Filter, useInventory } from "../Inventory";
import { scope, speed, type VpnRow } from "../vpn";
import { applied, policyState, summary } from "../../state/policy";
import TrafficStats from "./TrafficStats";

const unknown = "待归属";
const small = "mt-1 block text-xs text-slate-500";
const source = (c: VpnRow) => (c.inferred ? "快照对账" : c.endedAt ? "代理事件" : "代理快照");
const confidence = (c: VpnRow) => (c.inferred ? "中" : !c.deviceId ? "低" : "高");
const ipNumber = (ip: string) => ip.split(".").reduce((a, b) => 256 * a + Number(b), 0);
const asRate = (value?: number) => (value === undefined ? "—" : fmtBytes(value) + "/s");
function Pair({ up, down, rate = false }: { up?: number; down?: number; rate?: boolean }) {
  return (
    <div className="space-y-1 whitespace-nowrap text-xs tabular-nums">
      <div className="flex items-center gap-1">
        <ArrowUp size={13} className="text-brand" />
        {rate ? asRate(up) : <Bytes value={up} />}
      </div>
      <div className="flex items-center gap-1">
        <ArrowDown size={13} className="text-sky-600" />
        {rate ? asRate(down) : <Bytes value={down} />}
      </div>
    </div>
  );
}
export default function Connections() {
  const { sessions, users, devices, stale, sample, refresh, pending, check, disconnect } =
    useInventory();
  const { openOp } = useOps(),
    { state, setState } = useProtoState();
  const { path, navigate } = useRouter();
  const initialId = new URLSearchParams(path.split("?")[1]).get("id");
  const [tab, choose] = useState(
      sessions.find((c) => c.id === initialId)?.endedAt ? "history" : "live",
    ),
    [user, setUser] = useState(""),
    [device, setDevice] = useState(""),
    [ip, setIp] = useState(""),
    [from, setFrom] = useState(""),
    [to, setTo] = useState("");
  const [detail, show] = useState(initialId || ""),
    [targets, ask] = useState<VpnRow[]>([]),
    [refreshing, setRefreshing] = useState(false);
  const realtime = tab === "live",
    stats = tab === "stats",
    empty = state === "empty",
    unavailable = state === "error";
  const rows = empty ? [] : sessions;
  const live = rows.filter((c) => !c.endedAt),
    history = rows.filter((c) => c.endedAt);
  function owner(c: VpnRow) {
    const linked = devices.find((d) => d.id === c.deviceId);
    return linked && !linked.userId
      ? "独立设备"
      : (users.find((u) => u.id === c.userId)?.login ?? unknown);
  }
  function isIndependent(c: VpnRow) {
    return !!devices.find((d) => d.id === c.deviceId && !d.userId);
  }
  function asset(c: VpnRow) {
    return devices.find((d) => d.id === c.deviceId)?.name ?? unknown;
  }
  const label = (c: VpnRow) => `${owner(c)} · ${asset(c)}${c.deviceId ? " / " + c.deviceId : ""}`;
  const list = realtime ? live : history;
  const session = list.find((c) => c.id === detail);
  const invalid = !!from && !!to && from > to;
  const filtered = list.filter((c) => {
    const t = fmtDateTime(c.startedAt).replace(" ", "T");
    return (
      (!user || owner(c) === user) &&
      (!device || deviceLabel(c) === device) &&
      c.sourceAddr.includes(ip.trim()) &&
      (!from || t >= from) &&
      (!to || t <= to)
    );
  });
  function deviceLabel(c: VpnRow) {
    return c.deviceId ? asset(c) + " / " + c.deviceId : unknown;
  }
  function strategy(c: VpnRow) {
    const linked = devices.find((d) => d.id === c.deviceId);
    if (!linked) return null;
    return {
      linked,
      state: policyState(linked, sessions, stale),
      summary: summary(applied(linked)),
    };
  }
  function clear() {
    setUser("");
    setDevice("");
    setIp("");
    setFrom("");
    setTo("");
  }
  function duration(c: VpnRow) {
    return Math.max(
      0,
      Math.floor((Date.parse(c.endedAt || sample) - Date.parse(c.startedAt)) / 1000),
    );
  }
  function refreshData() {
    setRefreshing(true);
    setTimeout(() => {
      refresh();
      setState("normal");
      setRefreshing(false);
    }, 400);
  }
  const focus = targets[0],
    problem =
      focus &&
      (check(targets) || (targets.some((c) => pending(c.deviceId)) && "设备正有其他任务执行中。"));
  function action(c: VpnRow) {
    const job = pending(c.id) || pending(c.deviceId),
      group = scope(sessions, c);
    const reason = check(group);
    return job ? (
      <button
        onClick={() => {
          show("");
          openOp(job.id);
        }}
      >
        <OpStatusTag status={job.status} />
      </button>
    ) : (
      <span title={reason}>
        <Button
          size="sm"
          variant="danger-outline"
          disabled={!!reason || refreshing}
          onClick={() => {
            show("");
            ask(group);
          }}
        >
          断开{group.length > 1 ? ` (${group.length})` : ""}
        </Button>
      </span>
    );
  }
  const cols: Column<VpnRow>[] = [
    {
      key: "user",
      title: "用户名",
      sortValue: owner,
      render: (c) => (
        <button onClick={() => show(c.id)} className="text-left font-medium text-brand">
          {isIndependent(c) ? (
            <Tag tone="brand">独立设备</Tag>
          ) : c.userId ? (
            owner(c)
          ) : (
            <Tag tone="warn">待归属</Tag>
          )}
          <span className={small + " font-normal"}>
            {c.id} · {c.client}
          </span>
        </button>
      ),
    },
    {
      key: "device",
      title: "设备 / ID · CN",
      sortValue: deviceLabel,
      render: (c) => (
        <>
          {deviceLabel(c)}
          <span className={small + " font-mono"}>{c.cn}</span>
        </>
      ),
    },
    {
      key: "policy",
      title: "路由策略",
      render: (c) => {
        const p = strategy(c);
        return p ? (
          <>
            <Tag tone={p.state.tone}>{p.state.label}</Tag>
            <span className={small}>{p.summary}</span>
          </>
        ) : (
          <span className="text-ink-3">待核对</span>
        );
      },
    },
    {
      key: "ip",
      title: "来源 / VPN IP",
      sortValue: (c) => ipNumber(c.sourceAddr),
      render: (c) => (
        <>
          {c.sourceAddr}
          <span className={small}>{c.vpn}</span>
        </>
      ),
    },
    {
      key: "start",
      title: "连接开始",
      sortValue: (c) => c.startedAt,
      render: (c) => (
        <>
          {fmtDateTime(c.startedAt, true).slice(5, 16)}
          <span className={small}>
            {realtime ? (stale ? "状态未知" : fmtDuration(duration(c))) : fmtDuration(duration(c))}
          </span>
        </>
      ),
    },
    {
      key: "bytes",
      title: "累计上传 / 下载",
      sortValue: (c) => c.bytesIn + c.bytesOut,
      render: (c) => <Pair up={c.bytesIn} down={c.bytesOut} />,
    },
    {
      key: "source",
      title: "来源 / 可信度",
      render: (c) => (
        <>
          {source(c)}
          <span className={small}>可信度 · {stale && realtime ? "未知" : confidence(c)}</span>
        </>
      ),
    },
  ];
  if (realtime) {
    cols[3].title = "开始 / 在线时长";
    cols.splice(5, 0, {
      key: "rate",
      title: "当前速率 ↑ / ↓",
      render: (c) => {
        const r = speed(c, sample, stale);
        return r.why ? (
          <span>
            —<span className={small}>{r.why}</span>
          </span>
        ) : (
          <Pair rate up={r.up} down={r.down} />
        );
      },
    });
    cols.push(
      {
        key: "sample",
        title: "最后采样",
        render: (c) => (
          <>
            {fmtDateTime(sample, true).slice(11)}
            <span className={small}>
              {stale ? "状态未知" : !c.deviceId ? "无法核对" : c.byCN ? "同 CN 范围" : "单条会话"}
            </span>
          </>
        ),
      },
      {
        key: "action",
        title: "操作",
        render: (c) => <div onClick={(e) => e.stopPropagation()}>{action(c)}</div>,
      },
    );
  } else {
    cols[3].title = "开始 / 时长";
    cols.splice(4, 0, {
      key: "end",
      title: "结束 / 原因",
      sortValue: (c) => c.endedAt!,
      render: (c) => (
        <>
          {fmtDateTime(c.endedAt).slice(5)}
          <div className={small}>
            {c.inferred && <Tag tone="warn">推断</Tag>} {c.reason}
          </div>
        </>
      ),
    });
    cols.push({
      key: "action",
      title: "操作",
      render: (c) => (
        <button className="text-brand" onClick={() => show(c.id)}>
          详情
        </button>
      ),
    });
  }
  const cards = [
    { title: "实时连接", n: live.length, icon: Activity },
    {
      title: "在线用户",
      n: new Set(live.map((c) => c.userId).filter(Boolean)).size,
      icon: UserRound,
    },
    {
      title: "在线设备",
      n: new Set(live.map((c) => c.deviceId).filter(Boolean)).size,
      icon: MonitorSmartphone,
    },
    { title: "待归属连接", n: live.filter((c) => !c.deviceId).length, icon: UserRoundSearch },
  ];
  return (
    <>
      <PageHeader
        title="VPN 连接"
        meta={
          <>
            <DemoBadge />
            <span className="text-xs text-ink-2">{TZ_LABEL}</span>
            <Freshness at={sample} unavailable={unavailable} forceStale={stale} />
          </>
        }
        actions={
          <Button loading={refreshing} icon={<RefreshCw size={15} />} onClick={refreshData}>
            刷新采样
          </Button>
        }
      />
      <Tabs
        className="mb-5"
        value={tab}
        onChange={(k) => {
          choose(k);
          clear();
          show("");
        }}
        tabs={[
          { key: "live", label: "实时连接" },
          { key: "history", label: "历史会话" },
          { key: "stats", label: "流量统计" },
        ]}
      />
      <div className="space-y-4">
        {stale && (
          <Banner tone="warn" title={`${unavailable ? "控制代理不可用" : "快照已过期"} · 状态未知`}>
            最后成功采集 {fmtDateTime(sample, true)}
            。仅展示历史快照，不计为在线，已暂停速率计算和断开操作。
          </Banner>
        )}
        {state === "loading" ? (
          <Card>
            <LoadingBlock rows={7} />
          </Card>
        ) : stats ? (
          <TrafficStats rows={rows} sample={sample} owner={owner} asset={asset} />
        ) : (
          <>
            {realtime && (
              <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
                {cards.map(({ title, n, icon: Icon }) => (
                  <Card
                    key={title}
                    className="flex items-center gap-2 p-3 sm:gap-4 sm:px-5 sm:py-4"
                  >
                    <span className="hidden sm:grid size-10 shrink-0 place-items-center rounded-lg bg-brand-soft text-brand">
                      <Icon size={20} />
                    </span>
                    <div>
                      <p className="text-sm text-ink-2">{title}</p>
                      <strong className="text-[24px] font-semibold">{stale ? "未知" : n}</strong>
                    </div>
                  </Card>
                ))}
              </div>
            )}
            <Card className="overflow-hidden">
              <FilterBar>
                <Filter
                  label="全部用户"
                  value={user}
                  set={setUser}
                  options={[...new Set(list.map(owner))]}
                />
                <Filter
                  label="全部设备"
                  value={device}
                  set={setDevice}
                  options={[...new Set(list.map(deviceLabel))]}
                />
                <SearchInput
                  className="w-40"
                  placeholder="搜索来源 IP"
                  value={ip}
                  onChange={setIp}
                />
                <span className="text-xs text-ink-2">开始时间</span>
                <Input
                  aria-label="开始时间下限"
                  className="!w-36"
                  type="date"
                  value={from}
                  onChange={(e) => setFrom(e.target.value)}
                />
                至
                <Input
                  aria-label="开始时间上限"
                  className="!w-36"
                  type="date"
                  value={to}
                  onChange={(e) => setTo(e.target.value)}
                />
                <Button variant="ghost" onClick={clear}>
                  重置
                </Button>
              </FilterBar>
              {invalid ? (
                <Banner tone="warn">结束时间不能早于开始时间。</Banner>
              ) : (
                <div className="[&_td]:whitespace-nowrap [&_td]:!px-2 [&_th]:!px-2 [&_td]:!py-3">
                  <DataTable
                    key={[tab, user, device, ip, from, to].join("|")}
                    rows={filtered}
                    columns={cols}
                    rowKey={(c) => c.id}
                    defaultSort={{ key: "start", dir: "desc" }}
                    pageSize={10}
                    onRowClick={(c) => show(c.id)}
                    empty={
                      <EmptyState
                        title="没有符合条件的会话"
                        desc="调整筛选条件或刷新采样后重试。"
                      />
                    }
                  />
                </div>
              )}
            </Card>
            <p className="flex items-start gap-2 text-xs leading-5 text-ink-2">
              <Info className="mt-0.5 shrink-0" size={14} />
              服务端视角：↑ 上传为服务端发往客户端，↓ 下载为服务端从客户端接收。
              {realtime
                ? "在线时长截至最后采样，速率基于相邻采样。未映射会话不计入用户、设备数，不能断开。"
                : "“推断”表示通过快照对账估算结束时间。连接记录保留期限待确认。"}{" "}
              IP 均为演示地址，实际地址池待核实。
            </p>
          </>
        )}
      </div>
      {session && (
        <Drawer
          open
          title={realtime ? "连接详情" : "历史会话详情"}
          subtitle={label(session)}
          onClose={() => (initialId ? navigate("/admin/connections") : show(""))}
          footer={realtime ? action(session) : null}
        >
          <div className="space-y-5">
            <DemoBadge />
            <DescList
              items={[
                { label: "会话 ID", value: session.id },
                { label: "当前连接标识 / 服务周期", value: session.client + " / " + session.epoch },
                {
                  label: "所属用户",
                  value: session.userId ? (
                    <Link className="text-brand" to={"/admin/users?id=" + session.userId}>
                      {owner(session)}
                    </Link>
                  ) : strategy(session)?.linked && !strategy(session)!.linked.userId ? (
                    <Tag tone="brand">独立设备</Tag>
                  ) : (
                    unknown
                  ),
                },
                {
                  label: "设备 / ID",
                  value: session.deviceId ? (
                    <Link className="text-brand" to={"/admin/devices?id=" + session.deviceId}>
                      {deviceLabel(session)}
                    </Link>
                  ) : (
                    unknown
                  ),
                },
                { label: "证书 CN", value: session.cn },
                {
                  label: "路由策略",
                  value: strategy(session) ? (
                    <>
                      <Tag tone={strategy(session)!.state.tone}>
                        {strategy(session)!.state.label}
                      </Tag>{" "}
                      · {strategy(session)!.summary}
                    </>
                  ) : (
                    "待核对"
                  ),
                },
                { label: "来源 IP", value: session.sourceAddr },
                { label: "VPN IP（演示）", value: session.vpn },
                { label: "开始时间", value: fmtDateTime(session.startedAt, true) },
                {
                  label: session.endedAt ? "结束时间" : "最后采样",
                  value: (
                    <>
                      {fmtDateTime(session.endedAt || sample, true)}{" "}
                      {session.inferred && <Tag tone="warn">推断</Tag>}
                    </>
                  ),
                },
                {
                  label: "时长",
                  value: stale && realtime ? "未知" : fmtDuration(duration(session)),
                },
                {
                  label: "状态 / 结束原因",
                  value: session.reason || (stale ? "状态未知" : "在线"),
                },
                {
                  label: "累计上传 / 下载",
                  value: <Pair up={session.bytesIn} down={session.bytesOut} />,
                },
                {
                  label: "采集来源 / 可信度",
                  value:
                    source(session) + " / " + (stale && realtime ? "未知" : confidence(session)),
                },
              ]}
            />
            {realtime && session.userId && check(scope(sessions, session)) && (
              <Banner tone="warn">{check(scope(sessions, session))}</Banner>
            )}
            {!session.userId &&
              (strategy(session)?.linked && !strategy(session)!.linked.userId ? (
                <Banner tone="neutral">该连接来自独立设备，仅管理员可管理，不关联本地用户。</Banner>
              ) : (
                <Banner tone="warn">未找到明确的证书与设备映射，保留为待归属。</Banner>
              ))}
            {realtime && strategy(session)?.state.label === "已应用，待重连" && (
              <Banner
                tone="warn"
                action={
                  <Link className="text-brand" to={`/admin/devices?id=${session.deviceId}`}>
                    查看设备策略
                  </Link>
                }
              >
                新策略已应用，但当前会话仍使用旧配置；请确认影响后断开并重新连接。
              </Banner>
            )}
            {realtime && session.byCN && (
              <Banner tone="warn">此采集来源仅支持按 CN 断开，影响同一 CN 的全部连接。</Banner>
            )}
          </div>
        </Drawer>
      )}
      <ConfirmDialog
        open={!!focus}
        spec={
          focus
            ? {
                title: focus.byCN ? "确认断开同 CN 的全部连接" : "确认断开 VPN 连接",
                danger: true,
                target: (
                  <div>
                    {label(focus)} · {focus.cn}
                    {targets.map((c) => (
                      <p className="text-xs" key={c.id}>
                        {c.id} · {c.client} / {c.epoch} · {c.sourceAddr} ·{" "}
                        {fmtDateTime(c.startedAt, true)}
                      </p>
                    ))}
                  </div>
                ),
                impact: [
                  focus.byCN
                    ? `只能按 CN 断开，包含筛选外的同 CN 会话，共 ${targets.length} 条。`
                    : "按当前连接标识断开上述单条会话，不影响同用户的其他设备。",
                  "不吊销设备证书，用户仍可重新连接。",
                  "执行前复核最新标识，等待新快照中目标消失后才判定成功。",
                ],
                interruption: "相关设备通过 VPN 进行的网络访问和文件传输会中断。",
                confirmLabel: `提交断开任务（${targets.length}）`,
              }
            : null
        }
        onCancel={() => ask([])}
        onConfirm={() => {
          disconnect(targets, label(focus));
          ask([]);
        }}
        blocked={problem || undefined}
      />
    </>
  );
}
