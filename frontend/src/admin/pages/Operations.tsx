import { useState } from "react";
import {
  RefreshCw,
  RotateCcw,
  Server,
  Database,
  Network,
  HardDrive,
  ShieldCheck,
  Activity,
  MonitorCog,
} from "lucide-react";
import { PageHeader, Button, Tabs, Card, SearchInput, CardHeader } from "../../ds/primitives";
import { Banner, EmptyState, LoadingBlock } from "../../ds/feedback";
import { DataTable, FilterBar } from "../../ds/table";
import { Tag, DemoBadge, OpStatusTag, opStatusMeta } from "../../ds/status";
import { StepBar } from "../../ds/task";
import { changeLock, useOps } from "../../state/ops";
import { useProtoState } from "../../state/proto";
import { ago } from "../../data/mock";
import { fmtDateTime, TZ_LABEL } from "../../lib/format";
import { Filter, now, useInventory } from "../Inventory";
import { useConfig } from "../ConfigStore";
import { Period, recent } from "./Alerts";
import Backups, { MaintenanceAction, archives } from "./Maintenance";
const services = [
  "OpenVPN",
  "控制代理",
  "管理 API",
  "PostgreSQL",
  "management",
  "磁盘",
  "PKI / CRL",
];
const icons = [Server, Activity, MonitorCog, Database, Network, HardDrive, ShieldCheck];
const logTemplates = [
  ["OpenVPN", "信息", "已接收服务状态快照"],
  ["控制代理", "警告", "采集延迟，等待下一采样周期"],
  ["管理 API", "信息", "已完成站内告警聚合"],
  ["PostgreSQL", "信息", "连接检查完成"],
  ["management", "错误", "探测超时，未取得有效响应"],
  ["磁盘", "信息", "空间检查完成"],
  ["PKI / CRL", "警告", "证书到期提醒已生成"],
];
const logs = Array.from({ length: 70 }, (_, i) => {
  const [service, level, text] = logTemplates[i % 7];
  return { id: String(i), at: ago(i < 14 ? i * 4 + 1 : i * 130), service, level, text };
});
const checks = [
  ["MGMT", "management 连通性"],
  ["SNAP", "状态快照"],
  ["PORT", "监听端口"],
  ["TUN", "tun 接口"],
  ["DNS", "DNS / 路由期望值"],
  ["FWD", "转发位"],
  ["NAT", "自有 NAT 链"],
  ["CCD", "CCD / IP 冲突"],
  ["PKI", "PKI / CRL"],
  ["DB", "数据库"],
  ["BKP", "备份状态"],
];
function status(v: string) {
  return (
    <Tag tone={v === "正常" ? "ok" : v === "异常" ? "bad" : v === "已过期" ? "warn" : "unk"}>
      {v}
    </Tag>
  );
}
function Records({ tasks }: { tasks: boolean }) {
  const { ops, openOp } = useOps(),
    [type, T] = useState(""),
    [level, L] = useState(""),
    [time, R] = useState(""),
    [q, Q] = useState("");
  const match = (text: string) => text.toLowerCase().includes(q.trim().toLowerCase());
  const list = ops.filter(
    (o) =>
      (!type || type === o.category) &&
      (!level || opStatusMeta[o.status].label === level) &&
      recent(o.createdAt, time) &&
      match(o.initiator),
  );
  return (
    <Card>
      <FilterBar>
        <Filter
          label={tasks ? "全部类型" : "全部服务"}
          options={tasks ? [...new Set(ops.map((o) => o.category))] : services}
          value={type}
          set={T}
        />
        <Filter
          label={tasks ? "全部状态" : "全部级别"}
          options={
            tasks ? Object.values(opStatusMeta).map((v) => v.label) : ["信息", "警告", "错误"]
          }
          value={level}
          set={L}
        />
        <Period limited={!tasks} value={time} set={R} />
        <SearchInput placeholder={tasks ? "搜索操作者" : "搜索脱敏关键词"} value={q} onChange={Q} />
        <Button
          variant="ghost"
          onClick={() => {
            T("");
            L("");
            Q("");
            R("");
          }}
        >
          重置
        </Button>
      </FilterBar>
      {tasks ? (
        <DataTable
          key={[type, level, time, q].join("|")}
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
            { key: "initiator", title: "操作者" },
            {
              key: "time",
              title: "提交时间",
              sortValue: (o) => o.createdAt,
              render: (o) => fmtDateTime(o.createdAt, true),
            },
            { key: "retry", title: "重试", render: (o) => o.retries || 0 },
            {
              key: "op",
              title: "操作",
              render: () => <button className="text-brand">详情</button>,
            },
          ]}
        />
      ) : (
        <>
          <Banner tone="neutral">
            只读 · 仅提供最近 7 天内最多 100 条脱敏摘要，不提供原始日志。
          </Banner>
          <DataTable
            key={[type, level, time, q].join("|")}
            rows={logs
              .filter(
                (x) =>
                  recent(x.at, time || "最近 7 天") &&
                  (!type || x.service === type) &&
                  (!level || x.level === level) &&
                  match(x.text),
              )
              .slice(0, 100)}
            pageSize={10}
            rowKey={(x) => x.id}
            columns={[
              {
                key: "time",
                title: "时间",
                sortValue: (x) => x.at,
                render: (x) => fmtDateTime(x.at, true),
              },
              { key: "service", title: "服务" },
              {
                key: "level",
                title: "级别",
                render: (x) => (
                  <Tag tone={x.level === "错误" ? "bad" : x.level === "警告" ? "warn" : "neutral"}>
                    {x.level}
                  </Tag>
                ),
              },
              { key: "text", title: "脱敏说明" },
            ]}
          />
        </>
      )}
    </Card>
  );
}
export default function Operations() {
  const [tab, set] = useState("服务健康"),
    [restart, show] = useState(false),
    [at, stamp] = useState(ago(1));
  const { ops, openOp } = useOps(),
    { state, setState } = useProtoState(),
    { sample, refresh, stale } = useInventory(),
    { failed, demo } = useConfig();
  const lock = changeLock(ops),
    last = ops.find((o) => ["重启", "恢复"].includes(o.category)),
    bad = failed || last?.status === "manual_recovery_required" || last?.status === "failed";
  const health = [
    ["queued", "running"].includes(last?.status || "") ? "未知" : bad ? "异常" : "正常",
    "正常",
    "正常",
    "正常",
    last?.status === "succeeded" && !failed ? "正常" : "异常",
    "已过期",
    "未知",
  ];
  const diagnostics = [
    "management 探测结果",
    "快照时效检查",
    "监听参数待现场核实",
    "接口信息待现场核实",
    "仅核验受管期望值",
    "转发状态待现场核实",
    "仅核验产品专属链",
    "演示地址池存在冲突隔离项",
    "吊销列表读回待核实",
    "基础连接探测",
    "最近归档完整性校验",
  ];
  const results = [
    health[4],
    "正常",
    "未知",
    "未知",
    demo && !failed ? "正常" : "未知",
    "未知",
    demo && !failed ? "正常" : "未知",
    demo ? "异常" : "未知",
    "未知",
    "正常",
    archives(ops)[0].ok ? "正常" : "异常",
  ];
  return (
    <>
      <PageHeader
        title="运维管理"
        meta={
          <>
            <DemoBadge />
            <span className="text-xs text-ink-2">{TZ_LABEL} · 本地模拟，不连接真实服务</span>
          </>
        }
        actions={
          tab === "服务健康" || tab === "只读诊断" ? (
            <>
              <Button
                icon={<RefreshCw size={15} />}
                onClick={() => {
                  refresh();
                  stamp(now());
                  setState("normal");
                }}
              >
                {tab === "服务健康" ? "重新采集" : "重新检查"}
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
            tabs={["服务健康", "服务日志", "操作任务", "备份与恢复", "只读诊断"].map((key) => ({
              key,
              label: key,
            }))}
            value={tab}
            onChange={set}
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
        {state === "loading" ? (
          <Card>
            <LoadingBlock rows={7} />
          </Card>
        ) : state === "empty" ? (
          <Card>
            <EmptyState />
          </Card>
        ) : state === "error" ? (
          <Banner tone="bad" action={<Button onClick={() => setState("normal")}>重试</Button>}>
            服务暂不可用，状态未知。
          </Banner>
        ) : tab === "服务健康" ? (
          <>
            <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
              {services.map((s, i) => {
                const Icon = icons[i],
                  time = i === 5 ? ago(18) : sample,
                  v = stale ? "已过期" : health[i];
                return (
                  <Card key={s} className="p-5">
                    <div className="flex items-center gap-3">
                      <span className="grid size-9 place-items-center rounded-lg bg-brand-soft text-brand">
                        <Icon size={19} />
                      </span>
                      <strong className="flex-1 text-[15px] font-semibold">{s}</strong>
                      {status(v)}
                    </div>
                    <p className="my-4 text-sm text-ink-2">
                      {v === "已过期"
                        ? "快照过期，当前状态未知"
                        : v === "未知"
                          ? "暂无有效读回，需现场核实"
                          : v === "异常"
                            ? i === 4
                              ? "最近一次探测超时"
                              : "健康核验未通过"
                            : "基础探测通过"}
                    </p>
                    <p className="border-t border-line pt-3 text-xs text-ink-3">
                      最后采集 {fmtDateTime(time, true)}
                    </p>
                  </Card>
                );
              })}
            </div>
            <Banner tone="neutral">
              采集快照超过 5 分钟后标记过期，不代表服务异常或正常。未知表示缺少可用读回。
            </Banner>
          </>
        ) : tab === "只读诊断" ? (
          <Card>
            <CardHeader title="预定义检查项" desc="仅返回检查代码与脱敏结论，不执行配置变更。" />
            <DataTable
              rows={checks}
              rowKey={(x) => x[0]}
              columns={[
                { key: "code", title: "检查代码", render: (x) => "TD-" + x[0] },
                { key: "item", title: "项目", render: (x) => x[1] },
                { key: "time", title: "检查时间", render: () => fmtDateTime(at, true) },
                {
                  key: "result",
                  title: "结果",
                  render: (x) =>
                    status(
                      stale || Date.now() - Date.parse(at) > 300000
                        ? "已过期"
                        : results[checks.indexOf(x)],
                    ),
                },
                { key: "detail", title: "脱敏说明", render: (x) => diagnostics[checks.indexOf(x)] },
              ]}
            />
          </Card>
        ) : tab === "备份与恢复" ? (
          <Backups />
        ) : (
          <Records key={tab} tasks={tab === "操作任务"} />
        )}
      </div>
      {restart && <MaintenanceAction kind="重启" close={() => show(false)} />}
    </>
  );
}
