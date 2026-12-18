import { useState } from "react";
import {
  FlaskConical,
  History,
  Pencil,
  Plus,
  RotateCcw,
  ShieldCheck,
  ArrowRight,
} from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
  DescList,
  Field,
  Input,
  PageHeader,
  Select,
  Tabs,
} from "../../ds/primitives";
import { Banner, EmptyState, LoadingBlock } from "../../ds/feedback";
import { Modal, ConfirmDialog, useToast } from "../../ds/overlay";
import { DemoBadge, Tag, OpStatusTag, Unverified } from "../../ds/status";
import { DataTable, FilterBar } from "../../ds/table";
import { useProtoState } from "../../state/proto";
import { useOps, type SubmitSpec } from "../../state/ops";
import { useSession } from "../../state/session";
import { fmtDateTime } from "../../lib/format";
import { useInventory, Filter, valid } from "../Inventory";
import { useConfig, changes, display, type Version, type Draft } from "../ConfigStore";
import {
  applied,
  defaultsFrom,
  diff as policyDiff,
  globalPush,
  policyState,
  summary,
  type Policy,
} from "../../state/policy";
import {
  pool,
  prefix,
  serviceFields,
  dnsFields,
  natFields,
  routes,
  validate,
  type Kind,
  type FieldSpec,
} from "../configModel";

const ip = "地址池 / IP",
  dns = "DNS / 路由";
function Pool({ edit, locked }: { edit: (id: string) => void; locked: boolean }) {
  const { demo, values, readAt, failed } = useConfig(),
    { users, devices } = useInventory(),
    { state } = useProtoState();
  const [filter, set] = useState("");
  const addresses = Object.entries(values).filter(([k]) => k.startsWith("ip:"));
  const rows = Array.from({ length: 32 }, (_, n) => {
    const bound = addresses.find(([, v]) => +v === n)?.[0].slice(3);
    const lease = ({ 16: "d5", 17: "d7" } as Record<number, string>)[n];
    const id = bound || (!values["ip:" + lease] && lease);
    const d = devices.find((d) => d.id === id);
    const method = n <= 4 || n === 31 ? "保留" : n === 12 ? "冲突" : n >= 16 ? "动态" : "静态";
    const note =
      n === 0
        ? "网络地址"
        : n === 31
          ? "广播地址"
          : n === 1
            ? "服务端"
            : n <= 4
              ? "保留段"
              : n === 12
                ? "冲突隔离"
                : d
                  ? "已分配"
                  : "空闲";
    return { n, d, method, note, user: users.find((u) => u.id === d?.userId)?.login };
  });
  const unknown = !demo || failed || state !== "normal" || Date.now() - Date.parse(readAt) > 300000;
  const metrics = [
    ["地址池", pool],
    ["总量", "32"],
    ["动态范围", ".16 – .30"],
    ["静态分配", addresses.length],
    ["保留地址", "6"],
    ["冲突", "1"],
    ["可用余量", rows.filter((r) => r.note === "空闲").length],
  ];
  return (
    <>
      <Card>
        <CardHeader
          title="地址池总览"
          desc="仅管理新平台地址分配，不包含旧平台盘点记录。"
          extra={
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              disabled={locked}
              onClick={() => edit("")}
            >
              设置固定 IP
            </Button>
          }
        />
        <div className="grid grid-cols-2 gap-4 p-5 sm:grid-cols-4 xl:grid-cols-[1.6fr_1fr_1.3fr_repeat(4,1fr)]">
          {metrics.map(([k, v]) => (
            <div key={k}>
              <p className="mb-2 text-xs text-ink-2">{k}</p>
              {unknown ? <Unverified /> : <span className="text-lg font-semibold">{v}</span>}
            </div>
          ))}
        </div>
      </Card>
      {demo && (
        <Banner tone="neutral">
          演示网段 {pool}：.0 为网络地址，.1 为服务端，.2–.4 保留，.31 为广播地址。静态范围
          .5–.15，其中 .12 冲突隔离。动态范围不可固定分配。
        </Banner>
      )}
      <Card>
        <FilterBar
          actions={
            <span className="text-xs text-ink-2">
              {unknown ? "等待可用的读回数据" : "按地址升序 · 演示数据"}
            </span>
          }
        >
          <Filter
            options={["静态", "动态", "保留", "冲突"]}
            value={filter}
            set={set}
            label="全部分配方式"
          />
        </FilterBar>
        <DataTable
          rows={unknown ? [] : rows.filter((r) => !filter || r.method === filter)}
          pageSize={10}
          rowKey={(r) => String(r.n)}
          empty={<EmptyState title="地址清单待核实" desc="未确认地址池前不展示推测值。" />}
          columns={[
            {
              key: "address",
              title: "IP 地址",
              sortValue: (r) => r.n,
              render: (r) => <span className="font-mono">{prefix + r.n}</span>,
            },
            { key: "method", title: "分配方式" },
            { key: "device", title: "设备", render: (r) => r.d?.name || "—" },
            { key: "user", title: "用户名" },
            {
              key: "note",
              title: "状态",
              render: (r) => <Tag tone={r.n === 12 ? "bad" : r.d ? "ok" : "neutral"}>{r.note}</Tag>,
            },
            { key: "at", title: "核验时间", render: () => fmtDateTime(readAt, true) },
            {
              key: "op",
              title: "操作",
              render: (r) =>
                r.method === "静态" && r.d ? (
                  <Button
                    size="sm"
                    variant="link"
                    disabled={locked || !valid(r.d)}
                    onClick={() => edit(r.d!.id)}
                  >
                    调整地址
                  </Button>
                ) : null,
            },
          ]}
        />
      </Card>
    </>
  );
}

export default function Configuration({ service }: { service: boolean }) {
  const {
    demo,
    activate,
    versions,
    current,
    actual,
    values,
    draft,
    save,
    failed,
    job,
    apply,
    readAt,
  } = useConfig();
  const { session } = useSession();
  const { users, devices, setDevices, pending, run, sessions, stale, refresh } = useInventory(),
    { openOp, ops } = useOps(),
    { state, setState } = useProtoState(),
    toast = useToast();
  const eligible = devices.filter(valid);
  const defaults = defaultsFrom(values, demo);
  const defaultPolicy = defaults
    ? {
        ...defaults,
        inherited: true,
        dnsInherited: true,
        dhcp: false,
        source: "服务端默认" as const,
      }
    : null;
  const policyUsage = {
    full: devices.filter((d) => applied(d)?.mode === "full").length,
    split: devices.filter((d) => applied(d)?.mode === "split").length,
    waiting: devices.filter((d) => policyState(d, sessions, stale).label === "已应用，待重连")
      .length,
    notReady: devices.filter((d) => d.configReady === false || !applied(d)).length,
  };
  const batchTargets = defaultPolicy
    ? eligible.filter((d) => {
        const current = applied(d);
        return (
          !current ||
          JSON.stringify(policyDiff(current, defaultPolicy)) !==
            JSON.stringify(["与当前版本一致（仍会生成新版本记录）"])
        );
      })
    : [];
  const [tab, select] = useState<Kind>(service ? "OpenVPN" : ip),
    [device, pick] = useState(eligible[0]?.id || ""),
    [editor, edit] = useState<Draft | null>(null),
    [review, preview] = useState<Draft | null>(null),
    [checked, pass] = useState(false),
    [confirm, ask] = useState(false),
    [version, view] = useState<Version | null>(null),
    [outcome, simulate] = useState<NonNullable<SubmitSpec["outcome"]>>("success"),
    [batchOpen, setBatchOpen] = useState(false),
    [batchOutcome, setBatchOutcome] = useState<"success" | "partial">("success");
  const label = (id: string) => {
    const d = devices.find((x) => x.id === id);
    return d
      ? `${d.userId ? users.find((u) => u.id === d.userId)?.login : "独立设备"} · ${d.name}`
      : "设备待核实";
  };
  const list = (kind: Kind, id: string): FieldSpec[] =>
    kind === ip
      ? [
          {
            key: "ip:" + id,
            label: "固定 IP · " + label(id),
            hint: "仅允许空闲静态地址 .5–.15，排除冲突与保留地址。",
          },
        ]
      : kind === dns
        ? [
            ...dnsFields,
            {
              key: "device:" + id,
              label: "单设备路由 · " + label(id),
              options: routes,
              hint: "与所有客户端共享路由进行重叠检查",
            },
          ]
        : kind === "NAT"
          ? natFields
          : serviceFields;
  const fields = list(tab, device);
  const unavailable =
    state !== "normal" || !!failed || (demo && Date.now() - Date.parse(readAt) > 300000);
  const locked = !demo || stale || unavailable || !!job || !!draft;
  const live = sessions.filter((c) => !c.endedAt).length;
  function start(id: string) {
    const fs = list(tab, id);
    edit({
      kind: tab,
      device: tab === ip || tab === dns ? id : undefined,
      fields: fs,
      values: {
        ...values,
        ...Object.fromEntries(
          fs.map((f) => [f.key, values[f.key] ?? (tab === ip ? "" : "未配置")]),
        ),
      },
    });
  }
  function issues(d: Draft) {
    const e = validate(d.fields, d.values, live);
    if (d.device && (!eligible.some((x) => x.id === d.device) || pending(d.device)))
      e.push("设备不可用或有关联任务，暂不能应用。");
    if (stale) e.push("连接快照过期，请刷新演示采样后重新预检。");
    if (unavailable) e.push("无法核对实测状态。");
    return e;
  }
  const errors = editor ? issues(editor) : [],
    problems = review ? issues(review) : [];
  const diff = review ? changes(review, values) : [],
    restart = diff.some((f) => f.restart);
  const impact =
    review?.kind === ip
      ? "仅影响目标设备。客户端需要重新连接后才能取得新地址。"
      : review?.kind === "NAT"
        ? "仅管理 TunnelDeck 专属链。转发或出口变化可能中断经过该链的连接，不修改其他链。"
        : restart
          ? `需要受控重启，${stale ? "当前连接数未知" : `当前 ${live} 条 VPN 连接可能中断`}，客户端需重新连接。`
          : "受控重载，无需重启。DNS 与路由变更需相关客户端重新连接。";
  function inspect(d: Draft) {
    save(d);
    edit(null);
    preview(d);
    pass(false);
    simulate("success");
  }
  const restoreFields = tab === ip ? [] : fields;
  function rollback(v: Version) {
    view(null);
    inspect({
      kind: tab,
      device: tab === dns ? device : undefined,
      fields: restoreFields,
      values: {
        ...values,
        ...Object.fromEntries(restoreFields.map((f) => [f.key, v.values[f.key] ?? "未配置"])),
      },
      target: v.number,
    });
  }
  const latest = ops.find((o) => versions.some((v) => v.task === o.id) || o.sim?.rollbackTarget);
  const selector = (id: string, onChange: (id: string) => void) => (
    <Select value={id} aria-label="目标设备" onChange={(e) => onChange(e.target.value)}>
      {eligible.map((d) => (
        <option key={d.id} value={d.id}>
          {label(d.id)}
        </option>
      ))}
    </Select>
  );
  function applyDefaultToDevices() {
    if (!defaultPolicy || !session || !batchTargets.length || locked) return;
    const keys = batchTargets.flatMap((d) => [d.id, ...(d.userId ? [d.userId] : [])]);
    run(
      keys,
      {
        title: `应用全局默认策略 · ${batchTargets.length} 台设备`,
        category: "策略应用",
        auditAction: "批量应用默认策略",
        auditTarget: `${batchTargets.length} 台设备 · 全局默认路由/DNS`,
        auditDiff: "逐设备创建策略版本；保存默认值不会自动回写已有设备",
        target: batchTargets
          .map(
            (d) =>
              `${d.name} · ${d.userId ? users.find((u) => u.id === d.userId)?.login : "独立设备"}`,
          )
          .join("、"),
        steps: [
          "预检全局默认策略与允许范围",
          "逐设备创建新策略版本",
          "备份并写入目标 CCD",
          "回读配置并提交应用版本",
        ],
        items: batchTargets.map(
          (d) =>
            `${d.name} · ${d.userId ? users.find((u) => u.id === d.userId)?.login : "独立设备"} · ${summary(defaultPolicy)}`,
        ),
        itemsStep: 1,
        outcome: batchOutcome === "partial" ? "partial" : "success",
        itemFail: batchOutcome === "partial" ? [batchTargets.length - 1] : undefined,
      },
      (op) => {
        if (!defaultPolicy) return;
        setDevices((xs) =>
          xs.map((d) => {
            const i = batchTargets.findIndex((target) => target.id === d.id);
            if (i < 0 || op.items?.[i]?.status === "failed") return d;
            const at = op.updatedAt;
            const version = Math.max(0, ...(d.policies ?? []).map((p) => p.version)) + 1;
            const policy: Policy = {
              ...defaultPolicy,
              version,
              by: session.login,
              at,
              reason: "应用默认策略",
              result: "已应用",
              appliedAt: at,
            };
            return {
              ...d,
              policies: [
                policy,
                ...(d.policies ?? []).map((p) =>
                  p.version === d.appliedPolicy ? { ...p, result: "已被替代" as const } : p,
                ),
              ],
              issuedPolicy: version,
              appliedPolicy: version,
              configReady: true,
              events: [`${fmtDateTime(at)} · 批量应用默认策略 v${version}`, ...(d.events ?? [])],
            };
          }),
        );
      },
    );
    setBatchOpen(false);
  }
  return (
    <>
      <PageHeader
        title={service ? "服务配置" : "网络管理"}
        desc={service ? "OpenVPN 受管参数与版本记录" : "地址分配、客户端网络参数与受管转发"}
        meta={
          <>
            <DemoBadge />
            {demo && (
              <span className="text-xs text-ink-2">
                演示沙箱 · 当前版本 v{current.number} · 最后成功读回 {fmtDateTime(readAt, true)}
              </span>
            )}
          </>
        }
        actions={
          !demo ? (
            <Button
              variant="primary"
              icon={<FlaskConical size={15} />}
              onClick={() => {
                activate();
                refresh();
              }}
            >
              开启演示沙箱
            </Button>
          ) : job ? (
            <Button onClick={() => openOp(job.id)}>
              查看执行任务 <OpStatusTag status={job.status} />
            </Button>
          ) : latest ? (
            <Button onClick={() => openOp(latest.id)}>
              最近任务 <OpStatusTag status={latest.status} />
            </Button>
          ) : null
        }
      />
      <div className="space-y-4">
        {failed ? (
          <Banner
            tone="bad"
            title="严重告警 · 回滚复验失败，需人工恢复"
            action={<Button onClick={() => openOp(failed)}>查看任务</Button>}
          >
            当前实测状态未知，暂停配置变更。请由运维人员现场核验后恢复。
          </Banner>
        ) : state === "loading" || state === "empty" ? null : unavailable || stale ? (
          <Banner
            tone="warn"
            action={
              <Button
                disabled={!!job}
                onClick={() => {
                  refresh();
                  if (demo) activate();
                  setState("normal");
                }}
              >
                刷新演示采样
              </Button>
            }
          >
            {unavailable ? "采集过期或不可用，实测状态未知" : "连接快照过期，在线数量未知"}
            ，暂不能应用。
          </Banner>
        ) : (
          <Banner tone={demo ? "neutral" : "info"}>
            {demo
              ? "当前为本地模拟环境。所有参数均为演示数据，不代表现场部署，也不会更改真实服务。"
              : "现场配置待核实，暂不可变更。开启演示沙箱可使用文档示例网段体验预检、应用和回滚。"}
          </Banner>
        )}
        {job && (
          <Banner
            title={
              job.status === "manual_recovery_required"
                ? "恢复失败，变更已锁定"
                : "任务已受理，变更尚未通过核验"
            }
          >
            表格保留上次已提交的版本和读回结果，不代表任务已经完成。
          </Banner>
        )}
        {draft && !job && !failed && (
          <Banner
            title={`${draft.kind} · 候选已保存，尚未生效`}
            action={
              <div className="flex gap-2">
                <Button onClick={() => save(null)}>放弃候选</Button>
                <Button variant="primary" onClick={() => inspect(draft)}>
                  查看差异
                </Button>
              </div>
            }
          >
            当前版本与实测值未改变。请先处理此候选再编辑其他配置。
          </Banner>
        )}
        {!service && (
          <Tabs<Kind>
            tabs={([ip, dns, "NAT"] as Kind[]).map((key) => ({ key, label: key }))}
            value={tab}
            onChange={select}
          />
        )}
        {!service && tab === dns && (
          <div className="mt-4 grid gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader
                title="全局默认策略"
                desc="仅供后续签发时选择“继承服务端默认”，保存不会回写已签发设备。"
                extra={
                  <Button
                    disabled={locked || !batchTargets.length}
                    onClick={() => setBatchOpen(true)}
                  >
                    应用到已有设备
                  </Button>
                }
              />
              <DescList
                items={[
                  {
                    label: "默认流量模式",
                    value: defaultPolicy ? summary(defaultPolicy) : <Unverified kind="待核实" />,
                  },
                  {
                    label: "默认路由",
                    value: defaultPolicy?.routes.join("、") || "不额外推送业务网段",
                  },
                  { label: "默认 DNS", value: defaultPolicy?.dns.join("、") || "不推送 DNS" },
                  { label: "待应用设备", value: `${batchTargets.length} 台` },
                ]}
              />
              <p className="mt-3 text-xs text-ink-2">
                修改默认值只影响后续“继承默认”的新证书；已有设备需要单独执行批量应用。
              </p>
            </Card>
            <Card>
              <CardHeader
                title="策略使用概览"
                desc="按当前生效策略统计，设备级策略版本保留独立快照。"
              />
              <div className="grid grid-cols-2 gap-4 text-sm">
                <div>
                  <p className="text-xs text-ink-2">全流量</p>
                  <strong className="text-xl">{policyUsage.full}</strong> 台
                </div>
                <div>
                  <p className="text-xs text-ink-2">指定网段</p>
                  <strong className="text-xl">{policyUsage.split}</strong> 台
                </div>
                <div>
                  <p className="text-xs text-ink-2">待重连</p>
                  <strong className="text-xl text-warn">{policyUsage.waiting}</strong> 台
                </div>
                <div>
                  <p className="text-xs text-ink-2">策略未就绪</p>
                  <strong className="text-xl text-bad">{policyUsage.notReady}</strong> 台
                </div>
              </div>
            </Card>
            <Card className="lg:col-span-2">
              <CardHeader
                title="允许范围与全局推送检查"
                desc="签发与策略调整只能使用批准的路由和 DNS。"
              />
              <div className="grid gap-3 text-sm sm:grid-cols-3">
                <div>
                  <p className="text-xs text-ink-2">批准路由</p>
                  <p className="mt-1 font-mono">{demo ? routes.slice(1).join("、") : "待核实"}</p>
                </div>
                <div>
                  <p className="text-xs text-ink-2">批准 DNS</p>
                  <p className="mt-1 font-mono">
                    {demo
                      ? values.dns + (values.secondary !== "未配置" ? "、" + values.secondary : "")
                      : "待核实"}
                  </p>
                </div>
                <div>
                  {values.push === globalPush ? (
                    <Tag tone="bad">发现全局推送冲突</Tag>
                  ) : (
                    <Tag tone={demo ? "ok" : "warn"}>{demo ? "未发现冲突" : "待核实"}</Tag>
                  )}
                  <p className="mt-1 text-xs text-ink-2">
                    {values.push === globalPush
                      ? "请前往服务配置处理全局路由/DNS推送。"
                      : "全局推送不会替代设备级策略。"}
                  </p>
                </div>
              </div>
            </Card>
            <Card className="lg:col-span-2">
              <CardHeader
                title="NAT / 转发覆盖"
                desc="已推送路由不等于已允许访问；NAT 是全局能力，不随证书复制。"
              />
              {demo ? (
                <div className="flex flex-wrap items-center gap-3 text-sm">
                  <Tag tone={values.forward === "开启" ? "ok" : "bad"}>
                    {values.forward === "开启" ? "转发已开启" : "转发未开启"}
                  </Tag>
                  <span>源 VPN：{values.source}</span>
                  <span>批准目的网段：{values.destination}</span>
                  <span>出口：{values.mode === "地址伪装" ? "地址伪装" : "未转换"}</span>
                  {values.forward === "开启" && values.mode === "地址伪装" ? (
                    <Tag tone="ok">演示覆盖可用</Tag>
                  ) : (
                    <Tag tone="bad">签发预检会阻断</Tag>
                  )}
                </div>
              ) : (
                <Unverified kind="待核实" note="现场转发与 NAT 覆盖尚未确认" />
              )}
            </Card>
          </div>
        )}
        {state === "loading" ? (
          <Card>
            <LoadingBlock rows={7} />
          </Card>
        ) : state === "empty" ? (
          <Card>
            <EmptyState />
          </Card>
        ) : tab === ip ? (
          <Pool
            edit={(id) => start(id || eligible[0]?.id || "")}
            locked={locked || !eligible.length}
          />
        ) : (
          <Card>
            <CardHeader
              title={tab === "NAT" ? "NAT 与转发" : service ? "OpenVPN 服务参数" : "DNS 与路由下发"}
              desc={
                tab === "NAT"
                  ? "操作范围仅限 TunnelDeck 专属链，不管理宿主机其他规则链。"
                  : "期望配置为已提交版本；候选保存不会改变服务状态。"
              }
              extra={
                <>
                  <Button
                    disabled={locked}
                    icon={<Pencil size={14} />}
                    onClick={() => start(device)}
                  >
                    编辑候选
                  </Button>
                </>
              }
            />
            {tab === dns && (
              <FilterBar>
                <span className="text-sm">单设备路由目标</span>
                {selector(device, pick)}
              </FilterBar>
            )}
            <DataTable
              rows={fields}
              rowKey={(f) => f.key}
              columns={[
                {
                  key: "label",
                  title: "配置项",
                  render: (f) => <div className="font-medium">{f.label}</div>,
                },
                {
                  key: "desired",
                  title: "期望配置",
                  render: (f) => (demo ? display(f.key, values[f.key]) : <Unverified />),
                },
                {
                  key: "actual",
                  title: "实测状态",
                  render: (f) =>
                    !demo || unavailable ? (
                      <Unverified kind={unavailable ? "未知" : "待核实"} />
                    ) : (
                      display(f.key, actual[f.key])
                    ),
                },
                {
                  key: "drift",
                  title: "偏差",
                  render: (f) =>
                    !demo || unavailable ? (
                      "未知"
                    ) : draft &&
                      draft.values[f.key] !== values[f.key] &&
                      changes(draft, values).some((x) => x.key === f.key) ? (
                      <Tag tone="warn">候选待应用</Tag>
                    ) : actual[f.key] === values[f.key] ? (
                      <Tag tone="ok">一致</Tag>
                    ) : (
                      <Tag tone="warn">存在偏差</Tag>
                    ),
                },
                {
                  key: "range",
                  title: "格式 / 允许范围",
                  render: (f) =>
                    f.range
                      ? `整数 ${f.range.join("–")}`
                      : f.hint || (f.options!.length > 3 ? "仅批准列表" : f.options!.join(" / ")),
                },
                {
                  key: "restart",
                  title: "生效方式",
                  render: (f) =>
                    f.restart ? (
                      <Tag tone="warn">需重启</Tag>
                    ) : tab === "NAT" ? (
                      "受控应用"
                    ) : (
                      "无需重启"
                    ),
                },
              ]}
            />
          </Card>
        )}
        <Card>
          <CardHeader
            title={
              <span className="flex items-center gap-2">
                <History size={16} />
                版本记录
              </span>
            }
            desc="仅健康核验通过的变更提交版本。失败与自动回滚记录见任务中心。"
          />
          <DataTable
            rows={demo ? versions : []}
            rowKey={(v) => String(v.number)}
            empty={<EmptyState compact title="暂无已核验版本" />}
            pageSize={5}
            columns={[
              {
                key: "v",
                title: "版本号",
                render: (v) => (
                  <span className="font-medium">
                    v{v.number} {v === current ? "· 当前" : ""}
                  </span>
                ),
              },
              { key: "kind", title: "模块" },
              { key: "by", title: "操作者" },
              { key: "at", title: "提交时间", render: (v) => fmtDateTime(v.at, true) },
              { key: "pre", title: "预检", render: () => <Tag tone="ok">通过</Tag> },
              {
                key: "result",
                title: "应用 / 健康",
                render: () => <Tag tone="ok">已应用 · 健康</Tag>,
              },
              {
                key: "diff",
                title: "变更",
                render: (v) => (
                  <Button variant="link" onClick={() => view(v)}>
                    查看差异
                  </Button>
                ),
              },
              {
                key: "rollback",
                title: "操作",
                render: (v) =>
                  tab === ip ? (
                    v.task ? (
                      <Button variant="link" onClick={() => openOp(v.task!)}>
                        查看任务
                      </Button>
                    ) : (
                      "—"
                    )
                  ) : (
                    <Button
                      size="sm"
                      icon={<RotateCcw size={13} />}
                      disabled={
                        locked ||
                        !restoreFields.some(
                          (f) => (v.values[f.key] ?? "未配置") !== (values[f.key] ?? "未配置"),
                        )
                      }
                      onClick={() => rollback(v)}
                    >
                      回滚{service ? "服务" : tab === "NAT" ? " NAT" : "路由与 DNS"}
                    </Button>
                  ),
              },
            ]}
          />
        </Card>
      </div>
      {batchOpen && (
        <Modal
          open
          width={720}
          title="应用全局默认策略到已有设备"
          desc="逐设备预览和执行任务；保存全局默认值本身不会自动修改已有设备。"
          onClose={() => setBatchOpen(false)}
          footer={
            <>
              <Button onClick={() => setBatchOpen(false)}>取消</Button>
              <Button
                variant="primary"
                disabled={!batchTargets.length || !defaultPolicy || locked}
                onClick={applyDefaultToDevices}
              >
                确认提交任务
              </Button>
            </>
          }
        >
          <div className="space-y-4">
            <div className="rounded-md border border-line bg-subtle p-3 text-sm">
              <p className="font-medium">
                新策略：{defaultPolicy ? summary(defaultPolicy) : "待核实"}
              </p>
              <p className="mt-1 text-xs text-ink-2">
                {defaultPolicy?.routes.join("、") || "不额外推送业务网段"} · DNS{" "}
                {defaultPolicy?.dns.join("、") || "不推送 DNS"}
              </p>
            </div>
            {batchTargets.length ? (
              <div className="divide-y divide-line rounded-md border border-line">
                {batchTargets.map((d) => (
                  <div key={d.id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-sm">
                    <span className="min-w-0 flex-1">
                      {d.name} ·{" "}
                      {d.userId ? users.find((u) => u.id === d.userId)?.login : "独立设备"}
                    </span>
                    <span className="text-xs text-ink-2">
                      {summary(applied(d))} → {defaultPolicy ? summary(defaultPolicy) : "待核实"}
                    </span>
                    <Tag tone="warn">可能需重连</Tag>
                  </div>
                ))}
              </div>
            ) : (
              <EmptyState compact title="没有需要应用的设备" />
            )}
            <Field label="评审演示 · 模拟逐项结果">
              <Select
                value={batchOutcome}
                onChange={(e) => setBatchOutcome(e.target.value as "success" | "partial")}
              >
                <option value="success">全部设备通过</option>
                <option value="partial">最后一项失败，保留逐项结果</option>
              </Select>
            </Field>
            <Banner tone="warn">
              应用只更新设备客户端配置，不保证正在建立的连接自动切换；任务完成后仍需设备重连。
            </Banner>
          </div>
        </Modal>
      )}
      {version && (
        <Modal
          open
          title={`v${version.number} · 版本差异`}
          onClose={() => view(null)}
          footer={
            version.task ? (
              <Button
                onClick={() => {
                  openOp(version.task!);
                  view(null);
                }}
              >
                查看任务
              </Button>
            ) : null
          }
        >
          {version.diff.map((s) => (
            <p key={s} className="py-1">
              {s}
            </p>
          ))}
        </Modal>
      )}
      {editor && (
        <Modal
          open
          width={660}
          title={"编辑候选 · " + editor.kind}
          desc="演示数据 · 保存候选不会直接应用。"
          onClose={() => edit(null)}
          footer={
            <>
              <Button onClick={() => edit(null)}>取消</Button>
              <Button
                variant="primary"
                disabled={!!errors.length || !changes(editor, values).length}
                onClick={() => {
                  inspect(editor);
                  toast({ tone: "info", title: "候选已保存，未应用" });
                }}
              >
                保存候选并查看差异
              </Button>
            </>
          }
        >
          <div className="grid gap-4 sm:grid-cols-2">
            {editor.kind === ip && (
              <Field label="目标设备">{selector(editor.device!, start)}</Field>
            )}
            {editor.fields.map((f) => {
              const set = (v: string) =>
                edit({ ...editor, values: { ...editor.values, [f.key]: v } });
              return (
                <Field
                  key={f.key}
                  label={f.label}
                  hint={
                    f.hint ??
                    (f.range ? `${f.range.join("–")} · ` : "") + (f.restart ? "需重启" : "无需重启")
                  }
                >
                  {f.options ? (
                    <Select
                      disabled={f.options.length === 1}
                      value={editor.values[f.key]}
                      onChange={(e) => set(e.target.value)}
                    >
                      {f.options.map((v) => (
                        <option key={v}>{v}</option>
                      ))}
                    </Select>
                  ) : (
                    <div className="flex items-center gap-2">
                      {editor.kind === ip && <span className="font-mono">{prefix}</span>}
                      <Input
                        type="number"
                        min={f.range?.[0] ?? 0}
                        max={f.range?.[1] ?? 31}
                        value={editor.values[f.key]}
                        onChange={(e) => set(e.target.value)}
                      />
                    </div>
                  )}
                </Field>
              );
            })}
          </div>
          <div className="mt-4">
            {errors.length ? (
              <Banner tone="bad">{errors.join(" ")}</Banner>
            ) : (
              <Banner tone="ok">
                {editor.kind === ip ? "可分配性检查通过" : "允许范围与路由重叠检查通过"}
              </Banner>
            )}
          </div>
        </Modal>
      )}
      {review && !confirm && (
        <Modal
          open
          title={
            review.target ? `回滚${review.kind}至 v${review.target}` : "差异与影响 · " + review.kind
          }
          desc={`演示沙箱 · 基线 v${current.number}，尚未生效`}
          width={650}
          onClose={() => preview(null)}
          footer={
            <>
              <Button onClick={() => preview(null)}>稍后处理</Button>
              {!review.target && (
                <Button
                  onClick={() => {
                    edit(review);
                    preview(null);
                  }}
                >
                  继续编辑
                </Button>
              )}
              <Button
                variant="primary"
                disabled={!diff.length || !!problems.length || !!job}
                icon={<ShieldCheck size={15} />}
                onClick={() => (checked ? ask(true) : pass(true))}
              >
                {checked ? "确认应用" : "执行预检"}
              </Button>
            </>
          }
        >
          <div className="space-y-4">
            {diff.map((f) => (
              <div
                key={f.key}
                className="flex flex-wrap items-center gap-3 border-b border-line pb-3 text-sm"
              >
                <span className="mr-auto font-medium">{f.label}</span>
                {display(f.key, values[f.key])}
                <ArrowRight size={15} />
                <span className="text-brand">{display(f.key, review.values[f.key])}</span>
              </div>
            ))}
            <Banner tone="warn" title="影响范围">
              {impact} {review.target && "仅回滚本次差异列出的参数，其他配置保持不变。"}
            </Banner>
            {!diff.length ? (
              <Banner tone="neutral">与当前版本一致，没有可应用的差异。</Banner>
            ) : problems.length ? (
              <Banner tone="bad">{problems.join(" ")}</Banner>
            ) : checked ? (
              <Banner tone="ok" title="预检通过">
                字段范围、地址冲突、路由重叠、会话上限和转发约束均已检查。
              </Banner>
            ) : null}
            <Field label="评审演示 · 模拟应用结果">
              <Select value={outcome} onChange={(e) => simulate(e.target.value as typeof outcome)}>
                <option value="success">健康检查通过</option>
                <option value="fail_rollback">健康检查失败，自动回滚并复验</option>
                <option value="manual">回滚复验失败，转人工恢复</option>
              </Select>
            </Field>
          </div>
        </Modal>
      )}
      <ConfirmDialog
        open={confirm}
        spec={
          review
            ? {
                title: review.target ? "确认回滚配置" : "确认应用候选",
                target: `${review.kind} · v${current.number} → ${review.target ? "回滚至 v" + review.target : "候选版本"}`,
                impact: [
                  ...diff.map(
                    (f) =>
                      f.label +
                      "：" +
                      display(f.key, values[f.key]) +
                      " → " +
                      display(f.key, review.values[f.key]),
                  ),
                  `应用前保存快照；失败时回滚至 v${current.number} 并复验。`,
                ],
                interruption: impact,
                danger: true,
                confirmLabel: "提交任务",
              }
            : null
        }
        blocked={job ? "当前存在变更锁，请稍后重新预检。" : problems[0]}
        onCancel={() => ask(false)}
        onConfirm={() => {
          if (review && diff.length && checked && !job && !problems.length) apply(review, outcome);
          ask(false);
          preview(null);
        }}
      />
    </>
  );
}
