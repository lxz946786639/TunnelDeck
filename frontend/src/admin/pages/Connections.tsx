import { useEffect, useRef, useState } from "react";
import {
  Activity,
  ArrowDown,
  ArrowUp,
  Info,
  MonitorSmartphone,
  RefreshCw,
  UserRound,
  UserRoundSearch,
} from "lucide-react";
import {
  Button,
  Checkbox,
  Card,
  CardHeader,
  DescList,
  Field,
  Input,
  PageHeader,
  SearchInput,
  Tabs,
} from "../../ds/primitives";
import { Banner, EmptyState, LoadingBlock } from "../../ds/feedback";
import { ConfirmDialog, Drawer } from "../../ds/overlay";
import { DataTable, FilterBar, type Column } from "../../ds/table";
import { Bytes, Freshness, OnlineBadge, OpStatusTag, Tag } from "../../ds/status";
import { useOps, useRefreshOnOpsComplete } from "../../state/ops";
import { useSystemSettings } from "../../state/systemSettings";
import { useRouter, Link } from "../../lib/router";
import { fmtDateTime, fmtDuration, TZ_LABEL, requestFailureMessage } from "../../lib/format";
import { listSessions, listSessionHistory, disconnectSession } from "../../api/admin";
import { useInventory } from "../Inventory";
import { sessionEndReasonLabel, sessionRow, type VpnRow } from "../vpn";
import TrafficStats from "./TrafficStats";
import type { ApiSession } from "../../api/types";
import { startVisiblePolling } from "../../lib/requests";

const unknown = "未知";
// 采集器每 15 秒刷新一次会话快照；页面可见时按同频轮询，保证统计及时更新。
const SESSION_POLL_INTERVAL_MS = 15_000;
const small = "mt-0.5 block text-xs text-ink-3";
const confidence = (c: VpnRow) => (c.inferred ? "推断" : c.confidence || "实测");
const source = (c: VpnRow) => (c.source ? c.source : "采集");
const ipNumber = (addr: string) => {
  const m = /^(\d+)\.(\d+)\.(\d+)\.(\d+)/.exec(addr || "");
  return m
    ? Number(m[1]) * 2 ** 24 + Number(m[2]) * 2 ** 16 + Number(m[3]) * 2 ** 8 + Number(m[4])
    : 0;
};
const asRate = (value?: number) => (value === undefined ? "—" : value + "/s");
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
  const { users, certificates, stale, sample, refresh } = useInventory();
  const { openOp, upsertOperation } = useOps();
  const settings = useSystemSettings();
  const { path, navigate } = useRouter();
  const initialId = new URLSearchParams(path.split("?")[1]).get("id");
  // 告警深链 /admin/connections?cert=<证书资产ID>：证书过滤按资产 ID 匹配，
  // 清单尚未加载或 ID 不在当前列表时过滤自然落空，不报错。
  const initialCert = new URLSearchParams(path.split("?")[1] ?? "").get("cert") ?? "";
  const [tab, choose] = useState<"live" | "history" | "stats">("live");
  const [rows, setRows] = useState<VpnRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [user, setUser] = useState("");
  const [certificate, setCertificateAsset] = useState(initialCert);
  const [ip, setIp] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  // 未归属会话（无关联证书，如认证未完成产生的 UNDEF 记录）默认隐藏，可勾选查看。
  const [hideUnattributed, setHideUnattributed] = useState(true);
  const [detail, show] = useState(initialId || "");
  const [targets, ask] = useState<VpnRow[]>([]);
  const [refreshing, setRefreshing] = useState(false);
  const [busy, setBusy] = useState(false);

  // silent 轮询不触发"刷新采样"按钮的加载态，避免每 15 秒闪烁一次。
  const load = async (silent = false) => {
    if (!silent) setRefreshing(true);
    try {
      const [liveResult, historyResult] = await Promise.all([listSessions(), listSessionHistory()]);
      const all = [...liveResult.items, ...historyResult.items];
      setRows(
        all.map((item: ApiSession) =>
          sessionRow(
            item,
            certificates.find((d) => d.id === item.certificate_id),
          ),
        ),
      );
      setError("");
    } catch (cause) {
      setError(requestFailureMessage(cause, "会话读取失败"));
    } finally {
      if (!silent) setRefreshing(false);
      setLoading(false);
    }
  };

  // 轮询始终调用最新闭包，certificates/users 映射更新后归属解析保持最新。
  const loadRef = useRef(load);
  loadRef.current = load;

  useRefreshOnOpsComplete(() => load());
  useEffect(() => {
    void load();
    const stopPolling = startVisiblePolling(() => loadRef.current(true), SESSION_POLL_INTERVAL_MS);
    return stopPolling;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const realtime = tab === "live",
    stats = tab === "stats";
  const live = rows.filter((c) => !c.endedAt),
    history = rows.filter((c) => c.endedAt);
  function owner(c: VpnRow) {
    const linked = certificates.find((d) => d.id === c.certificateId);
    return linked && !linked.userId
      ? "独立证书"
      : (users.find((u) => u.id === (linked?.userId ?? c.userId))?.login ?? unknown);
  }
  function isIndependent(c: VpnRow) {
    return !!certificates.find((d) => d.id === c.certificateId && !d.userId);
  }
  function asset(c: VpnRow) {
    return certificates.find((d) => d.id === c.certificateId)?.name ?? unknown;
  }
  const label = (c: VpnRow) =>
    `${owner(c)} · ${asset(c)}${c.certificateId ? " / " + c.certificateId : ""}`;
  const list = realtime ? live : history;
  const session = list.find((c) => c.id === detail);
  const invalid = !!from && !!to && from > to;
  const filtered = list.filter((c) => {
    const t = fmtDateTime(c.startedAt).replace(" ", "T");
    return (
      (!user || owner(c) === user) &&
      (!certificate || c.certificateId === certificate) &&
      c.sourceAddr.includes(ip.trim()) &&
      (!from || t >= from) &&
      (!to || t <= to) &&
      (!hideUnattributed || !!c.certificateId)
    );
  });
  function certificateLabel(c: VpnRow) {
    return c.certificateId ? asset(c) + " / " + c.certificateId : unknown;
  }
  // 证书过滤选项以资产 ID 为值、展示文本保持「名称 / ID」；同一证书多会话去重。
  const certificateOptions = (() => {
    const seen = new Map<string, string>();
    for (const c of list) {
      if (c.certificateId && !seen.has(c.certificateId))
        seen.set(c.certificateId, certificateLabel(c));
    }
    return [...seen.entries()];
  })();
  function clear() {
    setUser("");
    setCertificateAsset("");
    setIp("");
    setFrom("");
    setTo("");
    setHideUnattributed(true);
  }
  function duration(c: VpnRow) {
    return Math.max(
      0,
      Math.floor((Date.parse(c.endedAt || sample) - Date.parse(c.startedAt)) / 1000),
    );
  }
  function refreshData() {
    void load();
    void refresh();
  }

  function action(c: VpnRow) {
    return (
      <span>
        <Button
          size="sm"
          variant="danger-outline"
          disabled={stale || refreshing || busy}
          onClick={() => {
            show("");
            ask([c]);
          }}
        >
          断开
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
            <Tag tone="brand">独立证书</Tag>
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
      key: "certificate",
      title: "证书 / ID · CN",
      sortValue: certificateLabel,
      render: (c) => (
        <>
          {certificateLabel(c)}
          <span className={small + " font-mono"}>{c.cn}</span>
        </>
      ),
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
            {realtime ? (
              stale ? (
                "状态未知"
              ) : (
                <>
                  <OnlineBadge className="mr-1 align-middle" />
                  {fmtDuration(duration(c))}
                </>
              )
            ) : (
              fmtDuration(duration(c))
            )}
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
    cols.push({
      key: "action",
      title: "操作",
      render: (c) => <div onClick={(e) => e.stopPropagation()}>{action(c)}</div>,
    });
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
            {c.inferred && <Tag tone="warn">推断</Tag>}{" "}
            {c.reason ? <span title={c.reason}>{sessionEndReasonLabel(c.reason)}</span> : ""}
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
      title: "在线证书",
      n: new Set(live.map((c) => c.certificateId).filter(Boolean)).size,
      icon: MonitorSmartphone,
    },
    { title: "待归属连接", n: live.filter((c) => !c.certificateId).length, icon: UserRoundSearch },
  ];
  const focus = targets[0];
  const doDisconnect = async () => {
    if (!focus || busy) return;
    setBusy(true);
    try {
      const result = await disconnectSession(focus.id);
      ask([]);
      upsertOperation({
        id: result.operation_id,
        title: "断开会话",
        category: "连接",
        target: "session · " + focus.id,
        initiator: "管理员",
        createdAt: new Date().toISOString(),
        updatedAt: new Date().toISOString(),
        status: "queued",
        currentStep: 0,
        attempts: 0,
        steps: [],
      });
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "断开任务创建失败"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader
        title="VPN 连接"
        meta={
          <>
            <span className="text-xs text-ink-2">{TZ_LABEL}</span>
            <Freshness at={sample} unavailable={!!error} forceStale={stale} />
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
        {error && (
          <Banner tone="bad" title="会话读取失败">
            {error} ·{" "}
            <button className="underline" onClick={() => void load()}>
              重试
            </button>
          </Banner>
        )}
        {stale && (
          <Banner tone="warn" title="快照已过期 · 状态未知">
            最后成功采集 {fmtDateTime(sample, true)}
            。仅展示历史快照，不计为在线，已暂停断开操作。
          </Banner>
        )}
        {loading ? (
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
                <select
                  className="h-9 rounded-md border border-line bg-surface px-2 text-sm"
                  value={user}
                  onChange={(e) => setUser(e.target.value)}
                  aria-label="全部用户"
                >
                  <option value="">全部用户</option>
                  {[...new Set(list.map(owner))].map((u) => (
                    <option key={u} value={u}>
                      {u}
                    </option>
                  ))}
                </select>
                <select
                  className="h-9 rounded-md border border-line bg-surface px-2 text-sm"
                  value={certificate}
                  onChange={(e) => setCertificateAsset(e.target.value)}
                  aria-label="全部证书"
                >
                  <option value="">全部证书</option>
                  {certificateOptions.map(([id, label]) => (
                    <option key={id} value={id}>
                      {label}
                    </option>
                  ))}
                  {certificate && !certificateOptions.some(([id]) => id === certificate) && (
                    <option value={certificate}>{certificate}</option>
                  )}
                </select>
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
                <Checkbox
                  checked={hideUnattributed}
                  onChange={setHideUnattributed}
                  label="隐藏未归属会话"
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
                    key={[tab, user, certificate, ip, from, to, hideUnattributed].join("|")}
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
                ? "在线时长截至最后采样。未映射会话不计入用户、证书数，不能断开。"
                : "“推断”表示通过快照对账估算结束时间。" +
                  (settings.connection_retention_days > 0
                    ? "连接记录在 " +
                      settings.connection_retention_days +
                      " 天后自动清理，可在系统管理 → 全局策略调整。"
                    : "连接记录自动清理已禁用，可在系统管理 → 全局策略调整。")}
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
                  ) : isIndependent(session) ? (
                    <Tag tone="brand">独立证书</Tag>
                  ) : (
                    unknown
                  ),
                },
                {
                  label: "证书 / ID",
                  value: session.certificateId ? (
                    <Link
                      className="text-brand"
                      to={"/admin/certificates?id=" + session.certificateId}
                    >
                      {certificateLabel(session)}
                    </Link>
                  ) : (
                    unknown
                  ),
                },
                { label: "证书 CN", value: session.cn },
                { label: "来源 IP", value: session.sourceAddr },
                { label: "VPN IP", value: session.vpn },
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
                  value: session.reason ? (
                    <span title={session.reason}>{sessionEndReasonLabel(session.reason)}</span>
                  ) : stale ? (
                    "状态未知"
                  ) : (
                    <OnlineBadge />
                  ),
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
            {!session.userId &&
              (isIndependent(session) ? (
                <Banner tone="neutral">该连接来自独立证书，仅管理员可管理，不关联本地用户。</Banner>
              ) : (
                <Banner tone="warn">未找到明确的证书与证书映射，保留为待归属。</Banner>
              ))}
          </div>
        </Drawer>
      )}
      <ConfirmDialog
        open={!!focus}
        spec={
          focus
            ? {
                title: "确认断开 VPN 连接",
                danger: true,
                target: (
                  <div>
                    {label(focus)} · {focus.cn}
                    <p className="text-xs" key={focus.id}>
                      {focus.id} · {focus.client} / {focus.epoch} · {focus.sourceAddr} ·{" "}
                      {fmtDateTime(focus.startedAt, true)}
                    </p>
                  </div>
                ),
                impact: [
                  "按当前连接标识断开该会话，不影响同用户的其他证书。",
                  "不吊销证书，用户仍可重新连接。",
                  "执行前复核最新标识，等待新快照中目标消失后才判定成功。",
                ],
                interruption: "相关证书通过 VPN 进行的网络访问和文件传输会中断。",
                confirmLabel: "提交断开任务",
              }
            : null
        }
        onCancel={() => ask([])}
        onConfirm={doDisconnect}
        busy={busy}
        blocked={stale ? "采样已过期，请先刷新取得新鲜状态。" : undefined}
      />
    </>
  );
}
