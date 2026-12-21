import { useRouter } from "../../lib/router";
import { useOps, useRefreshOnOpsComplete } from "../../state/ops";
import { useCallback, useEffect, useState } from "react";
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
import { Tag } from "../../ds/status";
import { Drawer } from "../../ds/overlay";
import { Banner, EmptyState } from "../../ds/feedback";
import { fmtDateTime } from "../../lib/format";
import { Filter } from "../Inventory";
import { listAuditEvents, type ApiOperation } from "../../api/admin";
import type { ApiAuditEvent } from "../../api/types";
import Clients from "./Clients";

const confirmed = [
  ["默认账号类型", "长期账号"],
  ["临时账号默认期限", "7 天"],
  ["每用户设备上限", "3 台"],
  ["密码最小长度", "6 位"],
  ["证书到期提醒", "30 / 14 / 7 / 1 天"],
];
const pendingPolicies = [
  "登录锁定阈值",
  "最长会话时长",
  "审计记录保留期限",
  "连接记录保留期限",
  "备份保留期限（待确认）",
  "RPO / RTO（待确认）",
];
const resultTone = (x: string): "ok" | "brand" | "bad" | "warn" =>
  ["成功", "succeeded", "success"].includes(x)
    ? "ok"
    : x === "已受理" || x === "accepted" || x === "partial"
      ? "brand"
      : ["失败", "failed", "error"].includes(x)
        ? "bad"
        : "warn";

function Policies() {
  return (
    <div className="space-y-4">
      <Banner tone="neutral">
        策略摘要仅供查看。生产阈值（登录锁定、异常流量等）按设计文档保持"待确认"，不在本系统硬编码。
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
          {pendingPolicies.map((name) => (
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

function Journal({ request }: { request: string }) {
  const { openOp } = useOps();
  const [entries, setEntries] = useState<ApiAuditEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [filters, set] = useState<Record<string, string>>({ request });
  const [selected, show] = useState<ApiAuditEvent>();
  const [detail, setDetail] = useState<ApiOperation | null>(null);

  const reload = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await listAuditEvents();
      setEntries(res.items);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, []);
  useRefreshOnOpsComplete(() => reload());
  useEffect(() => {
    void reload();
  }, [reload]);

  const openDetail = (ev: ApiAuditEvent) => {
    show(ev);
    setDetail(null);
    const target = (ev.target_id || "").trim();
    if (target) {
      void (async () => {
        try {
          const res = await fetch("/api/v1/operations/" + encodeURIComponent(target));
          if (res.ok) setDetail((await res.json()).operation as ApiOperation);
        } catch {
          /* 无关联任务详情时忽略 */
        }
      })();
    }
  };

  const control = (k: string) => ({
    value: filters[k] || "",
    set: (v: string) => set({ ...filters, [k]: v }),
  });
  const rows = entries.filter((x) =>
    (["actor", "action", "request_id", "target_id"] as const).every((k) =>
      String(x[k] ?? "").toLowerCase().includes((filters[k] || "").trim().toLowerCase()),
    ) &&
    (["source", "result"] as const).every((k) => !filters[k] || x[k] === filters[k]),
  );
  return (
    <div className="space-y-4">
      <div className="flex items-center gap-2 text-sm text-ink-2">
        <LockKeyhole size={15} />
        审计仅追加，不可修改或删除。列表时间为 {fmtDateTime(entries[0]?.created_at, true).slice(-9)}
      </div>
      {error && <Banner tone="bad">{error}</Banner>}
      <Card>
        <FilterBar>
          {(["actor", "action", "request_id", "target_id"] as const).map((k, i) => (
            <SearchInput
              key={k}
              className="w-40"
              placeholder={["搜索操作者", "搜索动作", "搜索请求 ID", "搜索目标"][i]}
              value={control(k).value}
              onChange={control(k).set}
            />
          ))}
          {(["source", "result"] as const).map((k, i) => (
            <Filter
              key={k}
              label={["全部来源", "全部结果"][i]}
              options={[...new Set(entries.map((x) => x[k]).filter(Boolean))]}
              {...control(k)}
            />
          ))}
          <Button variant="ghost" onClick={() => set({})}>
            重置
          </Button>
        </FilterBar>
        <DataTable
          key={JSON.stringify(filters)}
          rows={rows}
          rowKey={(x) => x.id}
          pageSize={10}
          state={loading ? "loading" : rows.length ? "ready" : "empty"}
          onRowClick={openDetail}
          columns={[
            {
              key: "created_at",
              title: "操作时间",
              sortValue: (x) => x.created_at,
              render: (x) => fmtDateTime(x.created_at, true),
            },
            { key: "actor", title: "操作者" },
            { key: "action", title: "动作" },
            {
              key: "target",
              title: "目标",
              render: (x) => (
                <span className="block max-w-44 truncate">
                  {x.target_type}
                  {x.target_id ? " · " + x.target_id : ""}
                </span>
              ),
            },
            {
              key: "result",
              title: "结果",
              render: (x) => <Tag tone={resultTone(x.result)}>{x.result}</Tag>,
            },
            {
              key: "request_id",
              title: "请求 ID",
              render: (x) => (
                <button className="font-mono text-xs text-brand">{x.request_id}</button>
              ),
            },
            { key: "source", title: "来源" },
            {
              key: "open",
              title: "操作",
              render: (x) => (
                <button className="text-brand" onClick={() => openDetail(x)}>
                  详情
                </button>
              ),
            },
          ]}
        />
        {!loading && !rows.length && <EmptyState compact title="暂无匹配的审计记录" />}
      </Card>
      {selected && (
        <Drawer
          open
          onClose={() => {
            show(undefined);
            setDetail(null);
          }}
          title="审计事件详情"
        >
          <DescList
            items={[
              { label: "操作者", value: selected.actor },
              { label: "动作", value: selected.action },
              {
                label: "目标",
                value: selected.target_type + (selected.target_id ? " · " + selected.target_id : ""),
              },
              { label: "结果", value: <Tag tone={resultTone(selected.result)}>{selected.result}</Tag> },
              { label: "北京时间（UTC+08:00）", value: fmtDateTime(selected.created_at, true) },
              {
                label: "UTC 时间",
                value: selected.created_at.replace("T", " ").slice(0, 19),
              },
              { label: "来源", value: selected.source },
              { label: "请求 ID", value: <span className="font-mono text-xs">{selected.request_id}</span> },
              {
                label: "关联任务",
                value: detail ? (
                  <button className="text-brand" onClick={() => openOp(detail.id)}>
                    {detail.type}（{detail.state}）
                  </button>
                ) : selected.target_id ? (
                  selected.target_id
                ) : (
                  "—"
                ),
              },
            ]}
          />
          <Banner className="mt-6" title="审计差异（已脱敏）" tone="neutral">
            {selected.diff && Object.keys(selected.diff).length
              ? JSON.stringify(selected.diff, null, 2)
              : "无差异内容"}
          </Banner>
          <Button
            className="mt-4"
            onClick={() => {
              set({ request_id: selected.request_id });
              show(undefined);
              setDetail(null);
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
  const request = new URLSearchParams(path.split("?")[1] ?? "").get("request") || "";
  const [tab, choose] = useState<"全局策略" | "操作审计" | "客户端安装包">(request ? "操作审计" : "全局策略");
  return (
    <>
      <PageHeader title="系统管理" meta={<Tag tone="neutral">真实数据</Tag>} />
      <div className="mb-5 overflow-auto">
        <Tabs
          className="min-w-max"
          tabs={[
            { key: "全局策略", label: "全局策略" },
            { key: "操作审计", label: "操作审计" },
            { key: "客户端安装包", label: "客户端安装包" },
          ]}
          value={tab}
          onChange={choose}
        />
      </div>
      {tab === "全局策略" ? (
        <Policies />
      ) : tab === "操作审计" ? (
        <Journal request={request} />
      ) : (
        <Clients />
      )}
    </>
  );
}
