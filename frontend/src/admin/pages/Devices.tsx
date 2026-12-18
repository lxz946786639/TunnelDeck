import { useState } from "react";
import { Download, Plus, RefreshCcw, Settings2 } from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
  DescList,
  Field,
  PageHeader,
  SearchInput,
  Select,
  Tabs,
} from "../../ds/primitives";
import { Banner, EmptyState } from "../../ds/feedback";
import {
  DemoBadge,
  Freshness,
  OpStatusTag,
  Tag,
  Unverified,
  certStatusMeta,
} from "../../ds/status";
import { ConfirmDialog, Drawer, Modal } from "../../ds/overlay";
import { DataTable, FilterBar } from "../../ds/table";
import { queue, stages, type Ticket } from "../../state/fleet";
import { record } from "../../state/system";
import { useSession } from "../../state/session";
import { fmtDateTime } from "../../lib/format";
import { Link, useRouter } from "../../lib/router";
import { useOps } from "../../state/ops";
import { useProtoState } from "../../state/proto";
import {
  active,
  Cert,
  count,
  expiring,
  Filter,
  ready,
  Records,
  useInventory,
  valid,
  type Account,
  type Asset,
} from "../Inventory";
import IssueWizard, { type IssuePreset } from "../IssueWizard";
import { PolicyAdjust } from "../PolicyForm";
import { applied, diff, issued, policyState, summary } from "../../state/policy";

const platforms = ["Windows", "macOS", "Linux", "iOS", "Android"];
const deviceKind = (p: string) => (["iOS", "Android"].includes(p) ? "移动设备" : "计算机");
const ownership = (d: Asset) => (d.userId ? "用户设备" : "独立设备");
const ownerName = (d: Asset, users: Account[]) =>
  d.userId ? (users.find((u) => u.id === d.userId)?.login ?? "未知用户") : "独立设备";
const deviceState = (d: Asset) =>
  d.failed ? "异常" : d.certStatus === "revoked" ? "已停用" : d.unissued ? "待配置" : "已登记";
const certMeaning = {
  吊销: "禁用配置下载，吊销证书并核验 CRL，断开关联会话。固定 IP 占用关系仍保留在设备记录中。",
  下载授权: "仅申请本次设备配置下载权限，需要独立审批并记录审计。原型不生成真实文件。",
} as const;
type CertAction = keyof typeof certMeaning;

function OwnershipTag({ device }: { device: Asset }) {
  return <Tag tone={device.userId ? "neutral" : "brand"}>{ownership(device)}</Tag>;
}

function Certificate({ device }: { device: Asset }) {
  const hash = Array.from(device.certSerial)
    .reduce((n, c) => Math.imul(n ^ c.charCodeAt(0), 16777619) >>> 0, 2166136261)
    .toString(16)
    .padStart(8, "0")
    .toUpperCase();
  const current = applied(device);
  const issuedPolicy = issued(device);
  return (
    <Card className="p-4">
      <DescList
        items={[
          { label: "设备", value: device.name },
          { label: "证书状态", value: <Cert d={device} /> },
          { label: "证书 CN", value: device.certCN },
          { label: "序列号（serial）", value: device.certSerial || "未签发" },
          {
            label: "指纹摘要（演示）",
            value: device.certSerial ? hash + "…" + device.certSerial.slice(-5) : "—",
          },
          { label: "生效时间", value: device.notBefore ? fmtDateTime(device.notBefore) : "—" },
          { label: "到期时间", value: device.notAfter ? fmtDateTime(device.notAfter) : "—" },
        ]}
      />
      <div className="mt-5 grid gap-3 sm:grid-cols-2">
        <div className="rounded-md border border-line p-3 text-sm">
          <p className="mb-2 text-xs text-ink-3">签发时策略</p>
          {issuedPolicy ? (
            <>
              <p className="font-medium">
                v{issuedPolicy.version} · {summary(issuedPolicy)}
              </p>
              <p className="mt-1 text-xs text-ink-2">
                {issuedPolicy.source} · {issuedPolicy.reason}
              </p>
            </>
          ) : (
            <Unverified kind="未配置" />
          )}
        </div>
        <div className="rounded-md border border-line p-3 text-sm">
          <p className="mb-2 text-xs text-ink-3">当前生效策略</p>
          {current ? (
            <>
              <p className="font-medium">
                v{current.version} · {summary(current)}
              </p>
              <p className="mt-1 text-xs text-ink-2">
                {current.result} · {current.appliedAt ? fmtDateTime(current.appliedAt) : "待应用"}
              </p>
            </>
          ) : (
            <Tag tone="warn">策略未就绪</Tag>
          )}
        </div>
      </div>
    </Card>
  );
}

function PolicyHistory({ device }: { device: Asset }) {
  const policies = device.policies ?? [];
  return (
    <Card>
      <CardHeader title="路由/DNS策略历史" desc="每次调整创建新版本，保留签发时策略和应用结果。" />
      {policies.length ? (
        <div className="divide-y divide-line">
          {policies.map((policy, index) => {
            const previous = policies[index + 1];
            return (
              <div key={policy.version} className="p-4 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">
                    v{policy.version} · {summary(policy)}
                  </span>
                  <Tag
                    tone={
                      policy.result === "已应用"
                        ? "ok"
                        : policy.result === "已被替代"
                          ? "neutral"
                          : "bad"
                    }
                  >
                    {policy.result}
                  </Tag>
                </div>
                <p className="mt-1 text-xs text-ink-2">
                  {policy.source} · {policy.by} · {fmtDateTime(policy.at)}
                </p>
                {previous && (
                  <details className="mt-2 text-xs">
                    <summary className="cursor-pointer text-brand">与上一版本差异</summary>
                    <ul className="mt-1 list-disc space-y-1 pl-5 text-ink-2">
                      {diff(previous, policy).map((item) => (
                        <li key={item}>{item}</li>
                      ))}
                    </ul>
                  </details>
                )}
              </div>
            );
          })}
        </div>
      ) : (
        <EmptyState compact title="暂无策略版本" />
      )}
    </Card>
  );
}

export default function Devices() {
  const [decision, decide] = useState<{ ticket: Ticket; approve: boolean } | null>(null);
  const [issue, setIssue] = useState<IssuePreset | null>(null);
  const [adjust, setAdjust] = useState<{ device: Asset; retry?: boolean } | null>(null);
  const deviceRequests = queue.useRows();
  const { session } = useSession();
  const { path, navigate } = useRouter();
  const query = new URLSearchParams(path.split("?")[1]);
  const { state, setState } = useProtoState();
  const { openOp, openedId } = useOps();
  const { users, devices, setDevices, pending, run, records, online, sample, stale, sessions } =
    useInventory();
  const [q, search] = useState("");
  const [owner, filterOwner] = useState("");
  const [ownershipFilter, setOwnership] = useState("");
  const [platform, setPlatform] = useState("");
  const [live, setLive] = useState(query.has("online") ? "在线" : "");
  const [status, setStatus] = useState("");
  const [cert, setCert] = useState(query.has("due") ? "即将到期" : "");
  const [id, select] = useState(query.get("id") || "");
  const [tab, setTab] = useState(query.has("cert") ? "证书" : "设备信息");
  const [action, ask] = useState<CertAction | null>(null);
  const [reason, setReason] = useState("");

  const clear = () => {
    search("");
    filterOwner("");
    setOwnership("");
    setPlatform("");
    setLive("");
    setStatus("");
    setCert("");
    if (path.includes("?")) navigate("/admin/devices");
  };
  const device = devices.find((v) => v.id === id);
  const account = device?.userId ? users.find((u) => u.id === device.userId) : undefined;
  const history = sessions
    .filter((c) => c.deviceId === id)
    .sort((x, y) => y.startedAt.localeCompare(x.startedAt));
  const target = users.find((u) => u.login === owner);
  const rows = devices.filter((x) => {
    const ownerText = ownerName(x, users);
    const p = policyState(x, sessions, stale);
    return (
      (!q ||
        [x.name, x.certCN, x.certSerial, ownerText]
          .join(" ")
          .toLowerCase()
          .includes(q.trim().toLowerCase())) &&
      (!owner || x.userId === target?.id) &&
      (!ownershipFilter || ownership(x) === ownershipFilter) &&
      (!platform || x.platform === platform) &&
      (!live || online(x) === live) &&
      (!status || status === deviceState(x)) &&
      (!cert ||
        (cert === "即将到期"
          ? expiring(x)
          : cert ===
            (x.failed
              ? "核验失败"
              : x.unissued
                ? "未签发"
                : certStatusMeta[x.certStatus].label))) &&
      !!p
    );
  });
  const requestStatus = (v: Asset) =>
    deviceRequests.some((r) => r.deviceId === v.id && r.status === "approved")
      ? "已批准并排队"
      : deviceRequests.some((r) => r.deviceId === v.id && r.status === "pending")
        ? "重签待审核"
        : "无";
  const policy = device ? policyState(device, sessions, stale) : null;
  const permission =
    device &&
    records(device.id).find(
      (o) =>
        o.category === "授权审计" &&
        o.status === "succeeded" &&
        o.target.includes(device.certSerial) &&
        !records(device.id).some((r) => r.category === "下载审计" && r.target === o.id),
    );
  const canManage =
    !!device && (!device.userId || (!!account && active(account))) && !pending(device.id);
  const canDownload = canManage && ready(device!);
  const full = !!device?.userId && count(devices, device.userId) >= 3;

  function review(r: Ticket, approve: boolean) {
    if (session?.role !== "admin" || r.status !== "pending") return;
    const user = users.find((u) => u.id === r.userId);
    const unavailable =
      !user ||
      !active(user) ||
      (r.kind === "new_device"
        ? count(devices, r.userId) +
            deviceRequests.filter(
              (t) => t.userId === r.userId && t.status === "approved" && t.kind === "new_device",
            ).length >=
          3
        : !devices.some(
            (x) => x.id === r.deviceId && x.userId === r.userId && x.certStatus !== "revoked",
          ));
    const result = !approve ? "rejected" : unavailable ? "failed" : "approved";
    const note = !approve
      ? "管理员未批准，请联系管理员核实用途。"
      : unavailable
        ? "账号、设备状态或名额校验未通过。"
        : "等待管理员处理，尚未生成新配置。";
    queue.set((xs) => xs.map((t) => (t.id === r.id ? { ...t, status: result, note } : t)));
    record(
      session.login,
      "设备申请审批",
      r.id,
      stages[result],
      result === "failed" ? "失败" : "成功",
    );
  }

  function revoke() {
    if (!device || action !== "吊销" || !canManage) return;
    const label = ownerName(device, users);
    ask(null);
    run(
      [device.id, ...(device.userId ? [device.userId] : [])],
      {
        title: `吊销设备证书 · ${device.name}`,
        category: "证书",
        auditAction: "证书吊销",
        auditTarget: `${label} · ${device.id}`,
        target: `${label} · ${device.name} · ${device.certCN}`,
        auditDiff: "证书吊销并核验 CRL；固定 IP 占用关系保留在设备记录",
        steps: [
          "禁用配置下载",
          "吊销设备证书",
          "发布并核验 CRL",
          "断开关联 VPN 会话",
          "核验下载限制与连接状态",
        ],
      },
      (op) => {
        if (op.status !== "succeeded") return;
        setDevices((xs) =>
          xs.map((x) =>
            x.id === device.id
              ? {
                  ...x,
                  certStatus: "revoked",
                  failed: false,
                  disconnected: true,
                  configReady: false,
                  events: [`${fmtDateTime(op.updatedAt)} · 吊销`, ...(x.events ?? [])],
                }
              : x,
          ),
        );
      },
    );
  }

  return (
    <>
      <PageHeader
        title="设备与证书"
        desc="新平台独立 PKI · 用户设备每人最多 3 台，独立设备由管理员单独维护。"
        meta={
          <>
            <DemoBadge />
            <Freshness at={sample} forceStale={stale} />
          </>
        }
        actions={
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setIssue({ kind: "existing" })}>签发证书</Button>
            <Button
              variant="secondary"
              icon={<Plus size={15} />}
              onClick={() => setIssue({ kind: "standalone" })}
            >
              新建独立设备并签发
            </Button>
            <Button
              variant="primary"
              icon={<Plus size={15} />}
              onClick={() => setIssue({ kind: "user" })}
            >
              新增用户设备
            </Button>
          </div>
        }
      />
      {state !== "error" && state !== "loading" && state !== "empty" && (
        <details className="mb-4 rounded-lg border border-line bg-surface p-4 text-sm">
          <summary className="cursor-pointer font-medium">
            设备申请 · {deviceRequests.filter((r) => r.status === "pending").length} 待审核
          </summary>
          {deviceRequests.map((r) => (
            <div
              key={r.id}
              className="mt-3 flex flex-wrap items-center gap-3 border-t border-line pt-3"
            >
              <div className="min-w-0 flex-1 break-all">
                {users.find((u) => u.id === r.userId)?.login} ·{" "}
                {r.kind === "new_device" ? "新增" : "重签"} · {r.deviceName} / {r.platform}
                <p className="text-xs text-ink-2">
                  {r.reason} · {fmtDateTime(r.createdAt)}
                </p>
              </div>
              {r.status === "pending" ? (
                <>
                  <Button onClick={() => decide({ ticket: r, approve: false })}>拒绝</Button>
                  <Button onClick={() => decide({ ticket: r, approve: true })}>批准并排队</Button>
                </>
              ) : (
                stages[r.status]
              )}
            </div>
          ))}
        </details>
      )}
      <Card>
        <FilterBar>
          <SearchInput value={q} onChange={search} placeholder="设备名 / 用户 / CN / 序列号" />
          <Filter
            label="全部归属"
            value={ownershipFilter}
            set={setOwnership}
            options={["用户设备", "独立设备"]}
          />
          <Filter
            label="全部用户"
            value={owner}
            set={filterOwner}
            options={users.map((u) => u.login)}
          />
          <Filter label="全部平台" value={platform} set={setPlatform} options={platforms} />
          <Filter label="连接状态" value={live} set={setLive} options={["在线", "离线", "未知"]} />
          <Filter
            label="设备状态"
            value={status}
            set={setStatus}
            options={["已登记", "待配置", "异常", "已停用"]}
          />
          <Filter
            label="证书状态"
            value={cert}
            set={setCert}
            options={[
              ...new Set(
                devices.map((x) =>
                  x.failed
                    ? "核验失败"
                    : x.unissued
                      ? "未签发"
                      : certStatusMeta[x.certStatus].label,
                ),
              ),
            ]}
          />
          <Button variant="ghost" onClick={clear}>
            重置
          </Button>
        </FilterBar>
        <DataTable<Asset>
          key={[q, owner, ownershipFilter, platform, live, status, cert].join("|")}
          rows={rows}
          rowKey={(x) => x.id}
          pageSize={5}
          state={state === "normal" || state === "stale" ? "ready" : state}
          onRetry={() => setState("normal")}
          onRowClick={(x) => {
            select(x.id);
            setTab("设备信息");
          }}
          columns={[
            {
              key: "name",
              title: "设备 / 归属",
              sortValue: (x) => x.name,
              render: (x) => (
                <button className="text-left font-medium text-brand">
                  {x.name}
                  <span className="block text-xs font-normal text-ink-2">
                    {ownerName(x, users)}
                  </span>
                  <span className="mt-1 block">
                    <OwnershipTag device={x} />
                  </span>
                </button>
              ),
            },
            {
              key: "os",
              title: "类型 / 系统",
              render: (x) => (
                <>
                  {deviceKind(x.platform)}
                  <p className="text-xs text-ink-2">{x.platform}</p>
                </>
              ),
            },
            { key: "state", title: "设备状态", render: deviceState },
            {
              key: "live",
              title: "连接 / 最后连接",
              render: (x) => (
                <>
                  <span className={online(x) === "在线" ? "text-ok" : ""}>{online(x)}</span>
                  <p className="text-xs text-ink-2">{fmtDateTime(x.lastSeenAt)}</p>
                </>
              ),
            },
            {
              key: "ip",
              title: "固定 IP",
              render: (x) =>
                x.fixedIp ? (
                  x.fixedIp + "（演示）"
                ) : (
                  <Unverified kind="未配置" note="新平台地址池待核实" />
                ),
            },
            {
              key: "policy",
              title: "证书 / 路由策略",
              render: (x) => {
                const s = policyState(x, sessions, stale);
                return (
                  <>
                    <Cert d={x} />
                    <p className="mt-1 text-xs text-ink-2">
                      {summary(applied(x))} ·{" "}
                      <span
                        className={
                          s.tone === "bad" ? "text-bad" : s.tone === "warn" ? "text-warn" : ""
                        }
                      >
                        {s.label}
                      </span>
                    </p>
                  </>
                );
              },
            },
            { key: "request", title: "申请状态", render: requestStatus },
            {
              key: "action",
              title: "操作",
              render: (x) => (
                <button
                  className="text-brand"
                  onClick={(e) => {
                    e.stopPropagation();
                    select(x.id);
                    setTab("证书");
                  }}
                >
                  管理证书
                </button>
              ),
            },
          ]}
        />
      </Card>
      {decision && (
        <Modal
          open
          title={decision.approve ? "确认批准并排队" : "确认拒绝申请"}
          onClose={() => decide(null)}
          footer={
            <>
              <Button onClick={() => decide(null)}>取消</Button>
              <Button
                variant={decision.approve ? "primary" : "danger"}
                onClick={() => {
                  review(decision.ticket, decision.approve);
                  decide(null);
                }}
              >
                确认{decision.approve ? "批准" : "拒绝"}
              </Button>
            </>
          }
        >
          <DescList
            items={[
              { label: "申请人", value: users.find((u) => u.id === decision.ticket.userId)?.login },
              {
                label: "设备",
                value: decision.ticket.deviceName + " · " + decision.ticket.platform,
              },
              {
                label: "申请类型",
                value: decision.ticket.kind === "reissue" ? "重签" : "新增设备",
              },
              { label: "申请理由", value: decision.ticket.reason },
            ]}
          />
          <Banner className="mt-4" tone="neutral">
            {decision.approve
              ? "通过校验后仅进入队列，不签发证书、不分配 IP。"
              : "申请将结束，不改变现有设备与连接。"}{" "}
            审核结果将记录操作审计。
          </Banner>
        </Modal>
      )}
      {device && (
        <Drawer
          open={!openedId}
          title={device.name}
          width={680}
          subtitle={
            <div className="flex flex-wrap items-center gap-2">
              <OwnershipTag device={device} />
              <span>
                {device.platform} · {device.id}
              </span>
              <DemoBadge />
            </div>
          }
          onClose={() => {
            select("");
            if (query.has("id")) navigate("/admin/devices");
          }}
        >
          <Tabs
            tabs={["设备信息", "证书", "审计与任务"].map((key) => ({ key, label: key }))}
            value={tab}
            onChange={setTab}
          />
          <div className="mt-5 space-y-5">
            {device.configReady === false && (
              <Banner tone="bad" title="证书已签发，客户端配置未就绪">
                配置下载已禁用，请重试受控应用或查看失败任务。
              </Banner>
            )}
            {pending(device.id) && (
              <Banner
                action={
                  <button
                    onClick={() => {
                      select("");
                      openOp(pending(device.id)!.id);
                    }}
                  >
                    <OpStatusTag status={pending(device.id)!.status} />
                  </button>
                }
              >
                任务已受理，核验未完成。
              </Banner>
            )}
            {tab === "设备信息" ? (
              <>
                <DescList
                  items={[
                    { label: "归属类型", value: <OwnershipTag device={device} /> },
                    {
                      label: "所属用户",
                      value:
                        device.userId && account ? (
                          <Link className="text-brand" to={`/admin/users?id=${account.id}`}>
                            {account.login}
                          </Link>
                        ) : (
                          "无（独立设备，仅管理员管理）"
                        ),
                    },
                    { label: "设备 ID", value: <span className="font-mono">{device.id}</span> },
                    {
                      label: "类型 / 平台",
                      value: deviceKind(device.platform) + " · " + device.platform,
                    },
                    { label: "设备状态", value: deviceState(device) },
                    { label: "连接状态", value: online(device) },
                    {
                      label: "固定 IP",
                      value: device.fixedIp ? (
                        device.fixedIp + "（演示）"
                      ) : (
                        <Unverified note="新地址池待核实" />
                      ),
                    },
                    {
                      label: "路由策略",
                      value: policy ? <Tag tone={policy.tone}>{policy.label}</Tag> : <Unverified />,
                    },
                  ]}
                />
                {!device.userId && (
                  <Banner tone="neutral">
                    独立设备不出现在普通用户门户，仅管理员可查看、下载配置和变更策略。
                  </Banner>
                )}
                <Card>
                  <CardHeader
                    title="流量转发与 DNS"
                    desc="仅显示结构化摘要，不展示 CCD 原文、命令或完整配置。"
                  />
                  {applied(device) ? (
                    <DescList
                      items={[
                        { label: "当前模式", value: summary(applied(device)) },
                        { label: "策略版本", value: `v${applied(device)!.version}` },
                        {
                          label: "路由",
                          value: applied(device)!.routes.join("、") || "仅保留 VPN 内网可达",
                        },
                        { label: "DNS", value: applied(device)!.dns.join("、") || "不推送 DNS" },
                        { label: "来源", value: applied(device)!.source },
                        {
                          label: "应用时间",
                          value: applied(device)!.appliedAt
                            ? fmtDateTime(applied(device)!.appliedAt)
                            : "待应用",
                        },
                      ]}
                    />
                  ) : (
                    <EmptyState compact title="策略未就绪" />
                  )}
                </Card>
                <Freshness at={sample} forceStale={stale} />
                <Card>
                  <CardHeader title="连接摘要" />
                  {history.length ? (
                    <p className="text-sm">
                      <Link className="text-brand" to={`/admin/connections?id=${history[0].id}`}>
                        查看最近会话
                      </Link>{" "}
                      · 共 {history.length} 条记录
                    </p>
                  ) : (
                    <EmptyState compact title="暂无连接记录" />
                  )}
                </Card>
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="primary"
                    icon={<Settings2 size={15} />}
                    disabled={!canManage || !valid(device)}
                    onClick={() => setAdjust({ device })}
                  >
                    调整路由/DNS策略
                  </Button>
                  {device.configReady === false && issued(device) && (
                    <Button
                      icon={<RefreshCcw size={15} />}
                      onClick={() => setAdjust({ device, retry: true })}
                    >
                      重试配置应用
                    </Button>
                  )}
                </div>
              </>
            ) : tab === "审计与任务" ? (
              <Records id={device.id} />
            ) : (
              <>
                <h3 className="font-semibold">当前证书 · {device.name}</h3>
                {device.unissued ? (
                  <Banner>尚未签发，此设备尚不能下载配置。</Banner>
                ) : (
                  <Certificate device={device} />
                )}
                {full && <Banner tone="warn">所属用户已有 3 台有效设备，不能重新签发。</Banner>}
                <div className="flex flex-wrap gap-2">
                  <Button
                    variant="primary"
                    disabled={
                      !canManage ||
                      (!device.unissued &&
                        device.certStatus !== "revoked" &&
                        device.certStatus !== "expired")
                    }
                    onClick={() => setIssue({ kind: "existing", deviceId: device.id })}
                  >
                    签发证书
                  </Button>
                  <Button
                    disabled={!canManage || !valid(device)}
                    onClick={() =>
                      setIssue({ kind: "existing", deviceId: device.id, purpose: "续期" })
                    }
                  >
                    续期
                  </Button>
                  <Button
                    disabled={!canManage || !valid(device)}
                    onClick={() =>
                      setIssue({ kind: "existing", deviceId: device.id, purpose: "密钥轮换" })
                    }
                  >
                    密钥轮换
                  </Button>
                  <Button
                    variant="danger-outline"
                    disabled={!canManage || device.unissued || device.certStatus === "revoked"}
                    onClick={() => ask("吊销")}
                  >
                    吊销
                  </Button>
                </div>
                {!device.userId && (
                  <Banner tone="neutral">
                    独立设备的证书操作、配置下载和策略变更仅管理员可执行，所有动作均记录审计。
                  </Banner>
                )}
                <Card className="space-y-3 p-4">
                  <h3 className="font-semibold">管理员配置下载</h3>
                  <p className="text-xs text-ink-2">
                    须独立授权并留存审计。仅证书有效且客户端配置已就绪时开放，演示不生成文件。
                  </p>
                  {permission && canDownload ? (
                    <Button
                      icon={<Download size={14} />}
                      onClick={() => {
                        select("");
                        run([device.id, ...(device.userId ? [device.userId] : [])], {
                          title: "模拟下载 · " + device.name,
                          target: permission.id,
                          category: "下载审计",
                          auditAction: "配置下载",
                          auditTarget: ownerName(device, users) + " · " + device.id,
                          auditDiff: "单次授权已核销，仅模拟下载",
                          steps: ["核销单次授权", "记录模拟下载审计，不生成配置"],
                        });
                      }}
                    >
                      模拟下载并记录审计
                    </Button>
                  ) : (
                    <>
                      <Field label="授权用途">
                        <Select
                          disabled={!canDownload}
                          value={reason}
                          onChange={(e) => setReason(e.target.value)}
                        >
                          <option value="">请选择用途</option>
                          <option>本人委托协助</option>
                          <option>设备交付</option>
                          <option>独立设备运维</option>
                        </Select>
                      </Field>
                      <Button disabled={!canDownload || !reason} onClick={() => ask("下载授权")}>
                        申请下载授权
                      </Button>
                      {!canDownload && (
                        <p className="text-xs text-warn">
                          {device.configReady === false
                            ? "客户端配置未就绪，暂不能下载。"
                            : "证书无效或设备任务处理中。"}
                        </p>
                      )}
                    </>
                  )}
                </Card>
                <PolicyHistory device={device} />
                <h3 className="font-semibold">证书时间线</h3>
                <div className="space-y-2 border-l-2 border-brand-line pl-4 text-sm">
                  {device.events?.map((v, i) => (
                    <p key={i}>{v}</p>
                  ))}
                  {!device.unissued && !device.events?.length && (
                    <p>{fmtDateTime(device.notBefore)} · 首次签发</p>
                  )}
                  {device.unissued && "暂无事件"}
                </div>
              </>
            )}
          </div>
        </Drawer>
      )}
      <ConfirmDialog
        open={!!action}
        spec={
          action && device
            ? {
                title: action === "下载授权" ? action : action + "设备证书",
                target: `${ownerName(device, users)} · ${device.name} · ${device.certCN}`,
                impact: [
                  certMeaning[action],
                  action === "下载授权"
                    ? "授权用途：" + reason
                    : "仅影响此设备；独立设备不会影响任何用户账号。",
                ],
                danger: action === "吊销",
                interruption: action === "吊销" ? "现有 VPN 会话可能中断。" : undefined,
                confirmLabel: action === "下载授权" ? "提交授权任务" : "提交吊销任务",
              }
            : null
        }
        blocked={device && !canManage ? "设备或关联账号不可用，请重新核对状态。" : undefined}
        onCancel={() => ask(null)}
        onConfirm={() => {
          if (action === "吊销") revoke();
          else if (action === "下载授权" && device && reason) {
            ask(null);
            run([device.id, ...(device.userId ? [device.userId] : [])], {
              title: "配置下载授权 · " + device.name,
              target: ownerName(device, users) + " · " + device.id + " · " + reason,
              category: "授权审计",
              auditAction: "配置下载授权",
              auditTarget: ownerName(device, users) + " · " + device.id,
              auditDiff: "单次授权已登记",
              steps: ["核验管理员身份与用途", "登记单次授权审计", "核验设备与证书有效性"],
            });
          }
        }}
      />
      {issue && <IssueWizard preset={issue} onClose={() => setIssue(null)} />}
      {adjust && (
        <PolicyAdjust device={adjust.device} retry={adjust.retry} onClose={() => setAdjust(null)} />
      )}
    </>
  );
}
