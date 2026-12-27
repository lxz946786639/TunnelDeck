import { useEffect, useState } from "react";
import { RefreshCw, RotateCcw } from "lucide-react";
import { PageHeader, Button, Tabs, Card, SearchInput, CardHeader } from "../../ds/primitives";
import { Banner, EmptyState, LoadingBlock } from "../../ds/feedback";
import { DataTable, FilterBar } from "../../ds/table";
import { Tag, OpStatusTag, opStatusMeta } from "../../ds/status";
import { StepBar } from "../../ds/task";
import { changeLock, useOps } from "../../state/ops";
import { fmtDateTime, TZ_LABEL, requestFailureMessage } from "../../lib/format";
import { useRouter } from "../../lib/router";
import { useInventory } from "../Inventory";
import { getServiceStatus, listLogs, runDiagnostic } from "../../api/admin";
import Backups, { MaintenanceAction } from "./Maintenance";
import { TrashPanel } from "./Trash";
import type { ApiDiagnostic, ApiLogEntry, ApiServerStatus } from "../../api/types";

const diagnosticChecks: [string, string][] = [
  ["agent_health", "控制代理健康"],
  ["management_connectivity", "management 连通性"],
  ["port_listening", "监听端口"],
  ["tun_forwarding", "tun 接口与转发"],
  ["nat_chain", "自有 NAT 链"],
  ["pki_consistency", "PKI / CRL 一致性"],
  ["ccd_consistency", "CCD / IP 一致性"],
  ["openvpn_status", "OpenVPN 状态"],
  ["database_backup_status", "数据库与备份状态"],
];

const logSources = [
  ["openvpn", "OpenVPN"],
  ["audit", "审计日志"],
] as const;

type OperationsTab = "服务健康" | "服务日志" | "操作任务" | "回收站" | "备份与恢复" | "只读诊断";

function initialOperationsTab(path: string): OperationsTab {
  const tab = new URLSearchParams(path.split("?")[1] ?? "").get("tab");
  if (tab === "tasks") return "操作任务";
  if (tab === "trash") return "回收站";
  return "服务健康";
}

function Records({ tasks }: { tasks: boolean }) {
  const { ops, openOp } = useOps();
  const [type, setType] = useState("");
  const [level, setLevel] = useState("");
  const [q, setQ] = useState("");
  const match = (text: string) => text.toLowerCase().includes(q.trim().toLowerCase());
  const list = ops.filter(
    (o) =>
      (!type || type === o.category) &&
      (!level || opStatusMeta[o.status].label === level) &&
      match(o.initiator || o.id),
  );
  return (
    <Card>
      <FilterBar>
        <select
          className="h-9 rounded-md border border-line bg-surface px-2 text-sm"
          value={type}
          onChange={(e) => setType(e.target.value)}
          aria-label="全部类型"
        >
          <option value="">全部类型</option>
          {[...new Set(ops.map((o) => o.category))].map((c) => (
            <option key={c} value={c}>
              {c}
            </option>
          ))}
        </select>
        <select
          className="h-9 rounded-md border border-line bg-surface px-2 text-sm"
          value={level}
          onChange={(e) => setLevel(e.target.value)}
          aria-label="全部状态"
        >
          <option value="">全部状态</option>
          {Object.values(opStatusMeta).map((v) => (
            <option key={v.label} value={v.label}>
              {v.label}
            </option>
          ))}
        </select>
        <SearchInput placeholder="搜索操作者或编号" value={q} onChange={setQ} />
        <Button
          variant="ghost"
          onClick={() => {
            setType("");
            setLevel("");
            setQ("");
          }}
        >
          重置
        </Button>
      </FilterBar>
      {tasks ? (
        <DataTable
          key={[type, level, q].join("|")}
          rows={list}
          defaultSort={{ key: "time", dir: "desc" }}
          rowKey={(o) => o.id}
          pageSize={10}
          onRowClick={(o) => openOp(o.id)}
          columns={[
            {
              key: "id",
              title: "任务 / 编号",
              render: (o) => (
                <button className="text-left font-medium text-brand">
                  {o.title}
                  <p className="text-xs text-ink-3">{o.id}</p>
                </button>
              ),
            },
            { key: "category", title: "类型" },
            { key: "status", title: "状态", render: (o) => <OpStatusTag status={o.status} /> },
            { key: "steps", title: "进度", width: 145, render: (o) => <StepBar steps={o.steps} /> },
            { key: "initiator", title: "操作者", render: (o) => o.initiator || "—" },
            {
              key: "time",
              title: "提交时间",
              sortValue: (o) => o.createdAt,
              render: (o) => fmtDateTime(o.createdAt, true),
            },
          ]}
        />
      ) : null}
    </Card>
  );
}

function Logs() {
  const [source, setSource] = useState<string>("openvpn");
  const [entries, setEntries] = useState<ApiLogEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [q, setQ] = useState("");

  const load = async () => {
    setLoading(true);
    try {
      const result = await listLogs(source, 200);
      setEntries(result.items ?? []);
      setError("");
    } catch (cause) {
      setError(requestFailureMessage(cause, "日志读取失败"));
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source]);

  const list = entries.filter(
    (e) =>
      !q ||
      (e.message + (e.actor ?? "") + (e.action ?? "")).toLowerCase().includes(q.toLowerCase()),
  );

  return (
    <Card>
      <CardHeader
        title="服务日志"
        desc="只读、脱敏后的最近日志；不提供任意命令执行。"
        extra={
          <div className="flex gap-2">
            {logSources.map(([key, label]) => (
              <Button
                key={key}
                size="sm"
                variant={source === key ? "primary" : "secondary"}
                onClick={() => setSource(key)}
              >
                {label}
              </Button>
            ))}
            <Button size="sm" icon={<RefreshCw size={14} />} onClick={() => void load()}>
              刷新
            </Button>
          </div>
        }
      />
      {error ? (
        <div className="p-4">
          <Banner tone="bad" title="日志读取失败">
            {error}
          </Banner>
        </div>
      ) : loading ? (
        <div className="p-4">
          <LoadingBlock rows={6} />
        </div>
      ) : (
        <>
          <div className="px-4 pb-2">
            <SearchInput placeholder="搜索日志内容" value={q} onChange={setQ} />
          </div>
          {list.length === 0 ? (
            <div className="p-4">
              <EmptyState compact title="暂无日志" />
            </div>
          ) : (
            <ul className="divide-y divide-line font-mono text-xs">
              {list.map((e, i) => (
                <li key={e.id ?? i} className="flex flex-wrap gap-2 px-4 py-2">
                  <span className="shrink-0 text-ink-3">
                    {e.created_at ? fmtDateTime(e.created_at, true) : (e.read_at ?? "")}
                  </span>
                  <span className="min-w-0 flex-1 break-all text-ink-2">{e.message}</span>
                </li>
              ))}
            </ul>
          )}
        </>
      )}
    </Card>
  );
}

function Diagnostics() {
  const [results, setResults] = useState<Record<string, ApiDiagnostic | "loading" | "error">>({});
  const [running, setRunning] = useState(false);

  const runAll = async () => {
    setRunning(true);
    const next: Record<string, ApiDiagnostic | "loading" | "error"> = {};
    for (const [key] of diagnosticChecks) next[key] = "loading";
    setResults(next);
    for (const [key] of diagnosticChecks) {
      try {
        const result = await runDiagnostic(key);
        setResults((current) => ({ ...current, [key]: result }));
      } catch {
        setResults((current) => ({ ...current, [key]: "error" }));
      }
    }
    setRunning(false);
  };

  return (
    <Card>
      <CardHeader
        title="预定义检查项"
        desc="仅返回检查代码与脱敏结论，不执行配置变更。"
        extra={
          <Button size="sm" loading={running} onClick={() => void runAll()}>
            全部检查
          </Button>
        }
      />
      <DataTable
        rows={diagnosticChecks}
        rowKey={(x) => x[0]}
        columns={[
          { key: "code", title: "检查代码", render: (x) => x[0] },
          { key: "item", title: "项目", render: (x) => x[1] },
          {
            key: "result",
            title: "结果",
            render: (x) => {
              const r = results[x[0]];
              if (!r || r === "loading") return <Tag tone="unk">未检查</Tag>;
              if (r === "error") return <Tag tone="bad">执行失败</Tag>;
              return (
                <Tag tone={r.status === "ok" ? "ok" : "bad"}>
                  {r.status === "ok" ? "通过" : "未通过"}
                </Tag>
              );
            },
          },
          {
            key: "detail",
            title: "脱敏说明",
            render: (x) => {
              const r = results[x[0]];
              if (!r || r === "loading" || r === "error") return "—";
              const details = r.details ?? {};
              return (
                <span className="break-all text-xs text-ink-2">
                  {Object.entries(details)
                    .map(
                      ([k, v]) =>
                        k + ": " + (typeof v === "object" ? JSON.stringify(v) : String(v)),
                    )
                    .join(" · ")
                    .slice(0, 160)}
                </span>
              );
            },
          },
          {
            key: "time",
            title: "检查时间",
            render: (x) => {
              const r = results[x[0]];
              return r && r !== "loading" && r !== "error" && r.checked_at
                ? fmtDateTime(r.checked_at, true)
                : "—";
            },
          },
        ]}
      />
    </Card>
  );
}

type ProbeState =
  | { kind: "loading" }
  | { kind: "ok"; detail: string; at?: string }
  | { kind: "bad"; detail: string; at?: string }
  | { kind: "error"; message: string };

const probeTag = (state: ProbeState) => {
  switch (state.kind) {
    case "loading":
      return <Tag tone="unk">探测中</Tag>;
    case "ok":
      return <Tag tone="ok">健康</Tag>;
    case "bad":
      return <Tag tone="bad">异常</Tag>;
    default:
      return <Tag tone="warn">探测失败</Tag>;
  }
};

/** 服务健康页签：实时探测 OpenVPN、控制代理与数据库的真实状态。 */
function ServiceHealth({ refreshKey }: { refreshKey: number }) {
  const [openvpn, setOpenvpn] = useState<ProbeState>({ kind: "loading" });
  const [agent, setAgent] = useState<ProbeState>({ kind: "loading" });
  const [database, setDatabase] = useState<ProbeState>({ kind: "loading" });

  useEffect(() => {
    let alive = true;
    setOpenvpn({ kind: "loading" });
    setAgent({ kind: "loading" });
    setDatabase({ kind: "loading" });
    getServiceStatus()
      .then((status: ApiServerStatus) => {
        if (!alive) return;
        setOpenvpn(
          status.online
            ? {
                kind: "ok",
                detail:
                  "版本 " +
                  (status.version || "未知") +
                  " · 在线会话 " +
                  status.sessions +
                  " · PID " +
                  (status.pid ?? "—") +
                  (status.uptime ? " · 运行 " + status.uptime : ""),
                at: status.checked_at,
              }
            : { kind: "bad", detail: "管理快照显示 OpenVPN 进程不在线", at: status.checked_at },
        );
      })
      .catch((cause) => {
        if (alive)
          setOpenvpn({
            kind: "error",
            message: requestFailureMessage(cause, "OpenVPN 状态读取失败"),
          });
      });
    runDiagnostic("agent_health")
      .then((result) => {
        if (!alive) return;
        if (result && result.status === "ok") {
          setAgent({ kind: "ok", detail: "控制代理响应正常", at: result.checked_at });
        } else {
          setAgent({ kind: "bad", detail: "控制代理健康检查未通过", at: result?.checked_at });
        }
      })
      .catch((cause) => {
        if (alive)
          setAgent({ kind: "error", message: requestFailureMessage(cause, "控制代理探测失败") });
      });
    runDiagnostic("database_backup_status")
      .then((result) => {
        if (!alive) return;
        const db = String(result?.details?.database ?? "");
        if (result && result.status === "ok" && db !== "unavailable") {
          setDatabase({ kind: "ok", detail: "数据库连接正常", at: result.checked_at });
        } else {
          setDatabase({ kind: "bad", detail: "数据库连通性检查未通过", at: result?.checked_at });
        }
      })
      .catch((cause) => {
        if (alive)
          setDatabase({ kind: "error", message: requestFailureMessage(cause, "数据库探测失败") });
      });
    return () => {
      alive = false;
    };
  }, [refreshKey]);

  const rows: { name: string; state: ProbeState }[] = [
    { name: "OpenVPN", state: openvpn },
    { name: "控制代理", state: agent },
    { name: "PostgreSQL", state: database },
  ];
  return (
    <Card>
      <CardHeader
        title="服务状态"
        desc="进入页面或点击“重新采集”时实时探测；结果仅代表当次探测，不代表历史状态。"
      />
      <div className="divide-y divide-line px-4">
        {rows.map(({ name, state }) => (
          <div key={name} className="flex items-center justify-between gap-3 py-4">
            <div className="min-w-0">
              <strong className="text-[15px] font-semibold">{name}</strong>
              <p className="mt-1 truncate text-xs text-ink-3">
                {state.kind === "loading"
                  ? "正在探测…"
                  : state.kind === "error"
                    ? state.message
                    : state.detail + (state.at ? "（" + fmtDateTime(state.at, true) + "）" : "")}
              </p>
            </div>
            {probeTag(state)}
          </div>
        ))}
      </div>
    </Card>
  );
}

export default function Operations() {
  const { path } = useRouter();
  const { stale } = useInventory();
  const { openOp } = useOps();
  const [tab, set] = useState<OperationsTab>(() => initialOperationsTab(path));
  const [restart, show] = useState(false);
  const [healthKey, setHealthKey] = useState(0);
  const lock = changeLock(useOps().ops);

  return (
    <>
      <PageHeader
        title="运维管理"
        desc="后台任务、服务日志、回收站、只读诊断与备份恢复。"
        meta={<span className="text-xs text-ink-2">{TZ_LABEL}</span>}
        actions={
          tab === "服务健康" ? (
            <>
              <Button icon={<RefreshCw size={15} />} onClick={() => setHealthKey((key) => key + 1)}>
                重新采集
              </Button>
              {tab === "服务健康" && (
                <Button
                  variant="danger-outline"
                  icon={<RotateCcw size={15} />}
                  onClick={() => show(true)}
                  disabled={!!lock || stale}
                >
                  重启 OpenVPN
                </Button>
              )}
            </>
          ) : null
        }
      />
      <div className="space-y-4">
        <div className="overflow-x-auto">
          <Tabs
            className="min-w-max"
            tabs={["服务健康", "服务日志", "操作任务", "回收站", "备份与恢复", "只读诊断"].map(
              (key) => ({
                key,
                label: key,
              }),
            )}
            value={tab}
            onChange={(k) => set(k as typeof tab)}
          />
        </div>
        {lock && (
          <Banner
            tone="warn"
            title="运维变更锁已启用"
            action={
              <Button size="sm" onClick={() => openOp(lock.id)}>
                查看任务
              </Button>
            }
          >
            {lock.title} ·{" "}
            {lock.status === "manual_recovery_required"
              ? "恢复未完成，请保留现场并联系运维人员。"
              : "核验完成前暂停其他变更。"}
          </Banner>
        )}
        {tab === "服务健康" ? (
          <>
            <ServiceHealth refreshKey={healthKey} />
            <Banner tone="neutral">
              详细健康状态请使用下方“只读诊断”逐项检查；日志请在“服务日志”查看。
            </Banner>
          </>
        ) : tab === "回收站" ? (
          <TrashPanel />
        ) : tab === "只读诊断" ? (
          <Diagnostics />
        ) : tab === "备份与恢复" ? (
          <Backups />
        ) : tab === "服务日志" ? (
          <Logs />
        ) : (
          <Records key={tab} tasks />
        )}
      </div>
      {restart && <MaintenanceAction kind="重启" close={() => show(false)} />}
    </>
  );
}
