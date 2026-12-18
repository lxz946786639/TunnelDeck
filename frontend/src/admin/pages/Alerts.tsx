import { useRouter, Link } from "../../lib/router";
import { useState } from "react";
import { BellRing, ShieldAlert, Clock3, CircleCheck, Repeat } from "lucide-react";
import { useConfig } from "../ConfigStore";
import { Filter } from "../Inventory";
import { states, type Incident } from "../incidents";
import {
  Card,
  PageHeader,
  Button,
  DescList,
  SearchInput,
  Textarea,
  Field,
} from "../../ds/primitives";
import { Drawer } from "../../ds/overlay";
import { DemoBadge, Tag, severityMeta } from "../../ds/status";
import { Banner } from "../../ds/feedback";
import { DataTable, FilterBar } from "../../ds/table";
import { useOps } from "../../state/ops";
import { useProtoState } from "../../state/proto";
import { fmtDateTime, TZ_LABEL } from "../../lib/format";
export function Period({
  value,
  set,
  limited = false,
}: {
  value: string;
  set: (v: string) => void;
  limited?: boolean;
}) {
  return (
    <Filter
      label={limited ? "最近 7 天" : "全部时间"}
      options={["最近 1 小时", "最近 24 小时", ...(limited ? [] : ["最近 7 天", "最近 30 天"])]}
      value={value}
      set={set}
    />
  );
}
export const recent = (at: string, range: string) =>
  !range ||
  Date.now() - Date.parse(at) <=
    (
      { "最近 1 小时": 1, "最近 24 小时": 24, "最近 7 天": 168, "最近 30 天": 720 } as Record<
        string,
        number
      >
    )[range] *
      3600000;
const severity = (a: Incident) => (
  <Tag tone={severityMeta[a.severity].tone}>{severityMeta[a.severity].label}</Tag>
);
const badge = (a: Incident) => (
  <Tag
    tone={
      a.status === "已解决"
        ? "ok"
        : a.status === "重新打开"
          ? "bad"
          : a.status === "待确认"
            ? "warn"
            : "brand"
    }
  >
    {a.status}
  </Tag>
);
export default function Alerts() {
  const { path, navigate } = useRouter();
  const initialId = new URLSearchParams(path.split("?")[1]).get("id");
  const { alerts, repeat, update } = useConfig(),
    { openOp, openedId } = useOps(),
    { state, setState } = useProtoState();
  const [level, L] = useState(""),
    [status, S] = useState(""),
    [category, C] = useState(""),
    [time, T] = useState(""),
    [q, Q] = useState(""),
    [id, show] = useState(initialId || ""),
    [note, N] = useState("");
  const reset = () => {
    L("");
    S("");
    C("");
    T("");
    Q("");
  };
  const list = alerts.filter(
    (a) =>
      (!level || severityMeta[a.severity].label === level) &&
      (!status || a.status === status) &&
      (!category || a.category === category) &&
      recent(a.lastAt, time) &&
      (a.title + a.source).toLowerCase().includes(q.trim().toLowerCase()),
  );
  const a = alerts.find((x) => x.id === id),
    ack = a?.events.find((e) => e.status === "已确认"),
    solution = a?.events.find((e) => e.status === "已解决");
  const cards = [
    { name: "待确认", icon: BellRing },
    { name: "严重", icon: ShieldAlert },
    { name: "处理中", icon: Clock3 },
    { name: "已解决", icon: CircleCheck },
  ];
  const open = (a: Incident) => {
    show(a.id);
    N("");
  };
  return (
    <>
      <PageHeader
        title="告警中心"
        desc="仅站内告警 · 按故障指纹合并，按最近检测时间排序"
        meta={
          <>
            <DemoBadge />
            <span className="text-xs text-ink-2">{TZ_LABEL}</span>
          </>
        }
      />
      <div className="mb-4 grid grid-cols-2 gap-4 lg:grid-cols-4">
        {cards.map(({ name, icon: Icon }) => (
          <Card key={name}>
            <button
              className="flex w-full items-center justify-between rounded-lg p-4 text-left hover:bg-subtle"
              onClick={() => {
                reset();
                name === "严重" ? L(name) : S(name);
              }}
            >
              <span className="text-sm text-ink-2">
                {name}
                <strong className="mt-1 block text-2xl font-semibold text-ink">
                  {state === "empty"
                    ? 0
                    : state === "loading" || state === "error"
                      ? "—"
                      : alerts.filter((x) =>
                          name === "严重" ? x.severity === "critical" : x.status === name,
                        ).length}
                </strong>
              </span>
              <span className="grid size-10 place-items-center rounded-lg bg-brand-soft text-brand">
                <Icon size={20} />
              </span>
            </button>
          </Card>
        ))}
      </div>
      <Card>
        <FilterBar>
          <SearchInput placeholder="搜索对象或故障" value={q} onChange={Q} />
          <Filter label="全部级别" options={["严重", "警告", "提示"]} value={level} set={L} />
          <Filter label="全部状态" options={[...states]} value={status} set={S} />
          <Filter
            label="全部类别"
            options={[...new Set(alerts.map((x) => x.category))]}
            value={category}
            set={C}
          />
          <Period value={time} set={T} />
          <Button variant="ghost" onClick={reset}>
            重置
          </Button>
        </FilterBar>
        <DataTable
          key={[level, status, category, time, q].join("|")}
          rows={list}
          state={state === "normal" || state === "stale" ? "ready" : state}
          onRetry={() => setState("normal")}
          rowKey={(x) => x.id}
          onRowClick={open}
          pageSize={10}
          columns={[
            { key: "severity", title: "级别", render: severity },
            {
              key: "title",
              title: "告警 / 对象",
              render: (x) => (
                <button className="text-left font-medium hover:text-brand">
                  {x.title}
                  <span className="block text-xs font-normal text-ink-3">{x.source}</span>
                </button>
              ),
            },
            { key: "category", title: "类别" },
            { key: "status", title: "状态", render: badge },
            {
              key: "firstAt",
              title: "首次检测",
              sortValue: (x) => x.firstAt,
              render: (x) => fmtDateTime(x.firstAt),
            },
            {
              key: "lastAt",
              title: "最近检测",
              sortValue: (x) => x.lastAt,
              render: (x) => fmtDateTime(x.lastAt),
            },
            { key: "count", title: "次数", sortValue: (x) => x.count },
            {
              key: "op",
              title: "操作",
              render: () => <button className="text-brand">详情</button>,
            },
          ]}
        />
      </Card>
      <p className="mt-4 text-xs text-ink-2">
        证书 / CA 到期提醒：30、14、7、1 天 · 登录锁定阈值：待确认 · 异常流量阈值：待确认
      </p>
      {a && (
        <Drawer
          open={!openedId}
          onClose={() => (initialId ? navigate("/admin/alerts") : show(""))}
          title={a.title}
          subtitle={
            <div className="flex gap-2">
              {severity(a)}
              {badge(a)}
              <DemoBadge />
            </div>
          }
          footer={
            <>
              {["待确认", "重新打开"].includes(a.status) ? (
                <Button variant="primary" onClick={() => update(id, "已确认")}>
                  确认告警
                </Button>
              ) : a.status === "已解决" ? (
                <Button
                  onClick={() => {
                    update(id, "重新打开", "需进一步复查");
                    N("");
                  }}
                >
                  重新打开
                </Button>
              ) : (
                <>
                  {a.status === "已确认" && (
                    <Button onClick={() => update(id, "处理中")}>开始处理</Button>
                  )}
                  <Button
                    variant="primary"
                    disabled={!note.trim()}
                    onClick={() => update(id, "已解决", note.trim())}
                  >
                    标记已解决
                  </Button>
                </>
              )}
            </>
          }
        >
          <div className="space-y-5">
            <Banner tone="neutral">
              已脱敏：仅显示故障类别、对象和检测结果。确认告警不代表故障已恢复。
            </Banner>
            <DescList
              items={[
                {
                  label: "对象",
                  value: ["TD-105", "TD-106", "TD-110"].includes(a.id) ? (
                    <Link
                      className="text-brand"
                      to={
                        "/admin/devices?id=" +
                        (
                          { "TD-105": "d2", "TD-106": "d4", "TD-110": "d5" } as Record<
                            string,
                            string
                          >
                        )[a.id] +
                        (a.category === "证书到期" ? "&cert=1" : "")
                      }
                    >
                      {a.source}
                    </Link>
                  ) : (
                    a.source
                  ),
                },
                { label: "类别", value: a.category },
                { label: "故障指纹", value: a.id },
                { label: "合并次数", value: a.count },
                { label: "首次检测", value: fmtDateTime(a.firstAt, true) },
                { label: "最后检测", value: fmtDateTime(a.lastAt, true) },
                {
                  label: "确认人 / 时间",
                  value: ack ? `${ack.by} · ${fmtDateTime(ack.at)}` : "待确认",
                },
                { label: "最近解决说明", value: solution?.note || "—" },
                {
                  label: "关联任务",
                  value: a.tasks.length
                    ? a.tasks.map((t) => (
                        <button key={t} className="block text-brand" onClick={() => openOp(t)}>
                          {t}
                        </button>
                      ))
                    : "无",
                },
              ]}
            />
            <Button icon={<Repeat size={14} />} onClick={() => repeat(a)}>
              演示：再次检测同一故障
            </Button>
            {["已确认", "处理中"].includes(a.status) && (
              <Field label="解决说明" required>
                <Textarea
                  maxLength={240}
                  placeholder="填写核验结论，请勿输入敏感信息"
                  value={note}
                  onChange={(e) => N(e.target.value)}
                />
              </Field>
            )}
            <h3 className="font-semibold">处理记录</h3>
            {a.events.map((e, i) => (
              <div key={i} className="border-l-2 border-brand-line pl-3 text-sm">
                {e.status} · {e.by}{" "}
                <span className="text-xs text-ink-3">{fmtDateTime(e.at, true)}</span>
                <p className="break-all text-ink-2">{e.note}</p>
              </div>
            ))}
            <p className="text-xs text-ink-3">首次检测 · {fmtDateTime(a.firstAt, true)}</p>
          </div>
        </Drawer>
      )}
    </>
  );
}
