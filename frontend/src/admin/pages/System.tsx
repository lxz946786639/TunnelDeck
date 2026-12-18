import { useRouter } from "../../lib/router";
import { useOps } from "../../state/ops";
import { useState } from "react";
import { ShieldCheck, Hourglass, LockKeyhole } from "lucide-react";
import {
  Card,
  CardHeader,
  PageHeader,
  Tabs,
  Button,
  SearchInput,
  DescList,
} from "../../ds/primitives";
import { DataTable, FilterBar } from "../../ds/table";
import { DemoBadge, Tag } from "../../ds/status";
import { Drawer } from "../../ds/overlay";
import { Banner } from "../../ds/feedback";
import { useProtoState } from "../../state/proto";
import { useAudit, type Audit } from "../../state/system";
import { fmtDateTime, TZ_LABEL } from "../../lib/format";
import { Filter } from "../Inventory";
import { Period, recent } from "./Alerts";
import Users from "./Users";
import Clients from "./Clients";
const confirmed = [
  ["默认账号类型", "长期账号"],
  ["临时账号默认期限", "7 天"],
  ["每用户设备上限", "3 台"],
  ["密码最小长度", "6 位"],
  ["证书到期提醒", "30 / 14 / 7 / 1 天"],
];
const pending = [
  "登录锁定阈值",
  "最长会话时长",
  "审计记录保留期限",
  "连接记录保留期限",
  "备份策略",
];
function Policies() {
  return (
    <div className="space-y-4">
      <Banner tone="neutral">
        策略摘要仅供查看。登录页的锁定计时仅为交互演示，生产策略待确认。
      </Banner>
      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader
            title={
              <span className="flex items-center gap-2">
                <ShieldCheck size={18} className="text-ok" />
                已确认策略
              </span>
            }
          />
          {confirmed.map(([name, v]) => (
            <div
              className="flex items-center justify-between border-b border-line px-5 py-4 last:border-0"
              key={name}
            >
              <span className="text-ink-2">{name}</span>
              <strong className="font-medium">{v}</strong>
            </div>
          ))}
        </Card>
        <Card>
          <CardHeader
            title={
              <span className="flex items-center gap-2">
                <Hourglass size={18} className="text-warn" />
                待确认策略
              </span>
            }
          />
          {pending.map((name) => (
            <div
              className="flex items-center justify-between border-b border-line px-5 py-4 last:border-0"
              key={name}
            >
              {name}
              <Tag tone="warn">待确认</Tag>
            </div>
          ))}
        </Card>
      </div>
    </div>
  );
}
const result = (x: Audit) => (
  <Tag
    tone={
      ["成功", "已成功"].includes(x.result)
        ? "ok"
        : x.result === "已受理"
          ? "brand"
          : ["失败", "需人工恢复"].includes(x.result)
            ? "bad"
            : "warn"
    }
  >
    {x.result}
  </Tag>
);
function Journal({ request }: { request: string }) {
  const { ops, openOp, openedId } = useOps();
  const entries = useAudit(),
    { state, setState } = useProtoState();
  const [filters, set] = useState<Record<string, string>>({ request }),
    [selected, show] = useState<Audit>();
  const control = (k: string) => ({
    value: filters[k] || "",
    set: (v: string) => set({ ...filters, [k]: v }),
  });
  const rows = entries.filter(
    (x) =>
      (["actor", "target", "request"] as const).every((k) =>
        x[k].toLowerCase().includes((filters[k] || "").trim().toLowerCase()),
      ) &&
      (["action", "result", "source"] as const).every((k) => !filters[k] || x[k] === filters[k]) &&
      recent(x.at, filters.time),
  );
  return (
    <div className="space-y-4">
      <div className="flex items-center gap-2 text-sm text-ink-2">
        <LockKeyhole size={15} />
        审计仅追加，不可修改或删除。列表时间为 {TZ_LABEL}，详情同时显示 UTC。
      </div>
      <Card>
        <FilterBar>
          {(["actor", "target", "request"] as const).map((k, i) => (
            <SearchInput
              key={k}
              className="w-40"
              placeholder={["搜索操作者", "搜索目标", "搜索请求 ID"][i]}
              value={control(k).value}
              onChange={control(k).set}
            />
          ))}
          {(["action", "result", "source"] as const).map((k, i) => (
            <Filter
              key={k}
              label={["全部动作", "全部结果", "全部来源"][i]}
              options={[...new Set(entries.map((x) => x[k]))]}
              {...control(k)}
            />
          ))}
          <Period {...control("time")} />
          <Button variant="ghost" onClick={() => set({})}>
            重置
          </Button>
        </FilterBar>
        <DataTable
          key={JSON.stringify(filters)}
          rows={rows}
          rowKey={(x) => x.request + x.at + x.result}
          pageSize={10}
          state={state === "stale" || state === "normal" ? "ready" : state}
          onRetry={() => setState("normal")}
          onRowClick={show}
          columns={[
            {
              key: "at",
              title: "操作时间",
              sortValue: (x) => x.at,
              render: (x) => fmtDateTime(x.at, true),
            },
            { key: "actor", title: "操作者" },
            { key: "action", title: "动作" },
            {
              key: "target",
              title: "目标",
              render: (x) => <span className="block max-w-44 truncate">{x.target}</span>,
            },
            { key: "result", title: "结果", render: result },
            {
              key: "request",
              title: "请求 ID",
              render: (x) => <button className="font-mono text-xs text-brand">{x.request}</button>,
            },
            { key: "source", title: "来源" },
            {
              key: "open",
              title: "操作",
              render: () => <button className="text-brand">详情</button>,
            },
          ]}
        />
      </Card>
      {selected && (
        <Drawer
          open={!openedId}
          onClose={() => show(undefined)}
          title="审计事件详情"
          subtitle={<DemoBadge />}
        >
          <DescList
            items={[
              { label: "操作者", value: selected.actor },
              { label: "动作", value: selected.action },
              { label: "目标", value: selected.target },
              { label: "结果", value: result(selected) },
              { label: "北京时间（UTC+08:00）", value: fmtDateTime(selected.at, true) },
              { label: "UTC 时间", value: selected.at.replace("T", " ").slice(0, 19) },
              { label: "来源", value: selected.source },
              { label: "请求 ID", value: selected.request },
              {
                label: "关联任务",
                value: !selected.operation ? (
                  "—"
                ) : ops.some((o) => o.id === selected.operation) ? (
                  <button className="text-brand" onClick={() => openOp(selected.operation!)}>
                    {selected.operation}
                  </button>
                ) : (
                  selected.operation + "（当前演示会话无任务详情）"
                ),
              },
            ]}
          />
          <Banner className="mt-6" title="脱敏差异" tone="neutral">
            {selected.diff}
          </Banner>
          <Button
            className="mt-4"
            onClick={() => {
              set({ request: selected.request });
              show(undefined);
            }}
          >
            仅查看同一请求
          </Button>
        </Drawer>
      )}
    </div>
  );
}
export default function System() {
  const { path } = useRouter();
  const request = new URLSearchParams(path.split("?")[1]).get("request") || "";
  const [tab, choose] = useState(request ? "操作审计" : "管理账号");
  return (
    <>
      <PageHeader title="系统管理" meta={<DemoBadge />} />
      <div className="mb-5 overflow-auto">
        <Tabs
          className="min-w-max"
          tabs={["管理账号", "全局策略", "操作审计", "客户端安装包"].map((key) => ({
            key,
            label: key,
          }))}
          value={tab}
          onChange={choose}
        />
      </div>
      {tab === "管理账号" ? (
        <Users system />
      ) : tab === "全局策略" ? (
        <Policies />
      ) : tab === "操作审计" ? (
        <Journal request={request} />
      ) : (
        <Clients />
      )}
    </>
  );
}
