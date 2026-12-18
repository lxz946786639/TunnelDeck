import { useState } from "react";
import { Plus, Download } from "lucide-react";
import {
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  SearchInput,
  Select,
  DescList,
  Tabs,
} from "../../ds/primitives";
import { Banner, EmptyState } from "../../ds/feedback";
import {
  DemoBadge,
  Freshness,
  Tag,
  certStatusMeta,
  OpStatusTag,
  Unverified,
  Bytes,
} from "../../ds/status";
import { Modal, ConfirmDialog, Drawer } from "../../ds/overlay";
import { DataTable, FilterBar } from "../../ds/table";
import { queue, stages, type Ticket } from "../../state/fleet";
import { record } from "../../state/system";
import { useSession } from "../../state/session";
import { type Device } from "../../data/mock";
import { fmtDateTime, fmtDate } from "../../lib/format";
import { Link, useRouter } from "../../lib/router";
import { useOps } from "../../state/ops";
import { useProtoState } from "../../state/proto";
import {
  active,
  Cert,
  count,
  expiring,
  Filter,
  newAsset,
  Records,
  serial,
  useInventory,
  valid,
  type Asset,
} from "../Inventory";
const platforms = ["Windows", "macOS", "Linux", "iOS", "Android"];
const kind = (p: string) => (["iOS", "Android"].includes(p) ? "移动设备" : "计算机");
const deviceState = (d: Asset) =>
  d.failed ? "异常" : d.certStatus === "revoked" ? "已停用" : d.unissued ? "待配置" : "已登记";
const meaning = {
  签发: "为该设备建立独立证书身份。只在签发与核验通过后允许下载。",
  续期: "沿用现有密钥，更新序列号和证书有效期，不轮换密钥。",
  密钥轮换: "替换密钥并签发新证书，旧凭据作废，必须重新下载配置。",
  吊销: "禁用下载，吊销证书并核验 CRL，断开关联会话。原证书不可恢复。",
  下载授权: "仅申请本次设备配置下载权限。需要独立审批与审计，原型不生成真实文件。",
};
type Action = keyof typeof meaning;
function Certificate({ d }: { d: Asset }) {
  const hash = Array.from(d.certSerial)
    .reduce((n, c) => Math.imul(n ^ c.charCodeAt(0), 16777619) >>> 0, 2166136261)
    .toString(16)
    .padStart(8, "0")
    .toUpperCase();
  return (
    <Card className="p-4">
      <DescList
        items={[
          { label: "设备", value: d.name },
          { label: "证书状态", value: <Cert d={d} /> },
          { label: "证书 CN", value: d.certCN },
          { label: "序列号（serial）", value: d.certSerial },
          { label: "指纹摘要（演示）", value: hash + "…" + d.certSerial.slice(-5) },
          { label: "生效时间", value: fmtDateTime(d.notBefore) },
          { label: "到期时间", value: fmtDateTime(d.notAfter) },
        ]}
      />
    </Card>
  );
}
export default function Devices() {
  const [decision, decide] = useState<{ ticket: Ticket; approve: boolean } | null>(null);
  const deviceRequests = queue.useRows(),
    { session } = useSession();
  function review(r: Ticket, approve: boolean) {
    if (session?.role !== "admin" || r.status !== "pending") return;
    const account = users.find((u) => u.id === r.userId);
    const unavailable =
      !account ||
      !active(account) ||
      (r.kind === "new_device"
        ? count(devices, r.userId) +
            deviceRequests.filter(
              (t) => t.userId === r.userId && t.status === "approved" && t.kind === "new_device",
            ).length >=
          3
        : !devices.some(
            (x) => x.id === r.deviceId && x.userId === r.userId && x.certStatus !== "revoked",
          ));
    const status = !approve ? "rejected" : unavailable ? "failed" : "approved";
    const note = !approve
      ? "管理员未批准，请联系管理员核实用途。"
      : unavailable
        ? "账号、设备状态或名额校验未通过。"
        : "等待管理员处理，尚未生成新配置。";
    queue.set((xs) => xs.map((t) => (t.id === r.id ? { ...t, status, note } : t)));
    record(
      session.login,
      "设备申请审批",
      r.id,
      stages[status],
      status === "failed" ? "失败" : "成功",
    );
  }

  const { path, navigate } = useRouter(),
    query = new URLSearchParams(path.split("?")[1]),
    { state, setState } = useProtoState(),
    { openOp, openedId } = useOps();
  const { users, devices, setDevices, pending, run, records, online, sample, stale, sessions } =
    useInventory();
  const [q, search] = useState(""),
    [owner, filter] = useState(""),
    [platform, system] = useState(""),
    [live, connection] = useState(query.has("online") ? "在线" : ""),
    [status, setStatus] = useState(""),
    [cert, setCert] = useState(query.has("due") ? "即将到期" : ""),
    [id, select] = useState(query.get("id") || ""),
    [tab, setTab] = useState(query.has("cert") ? "证书" : "设备信息");
  const [create, modal] = useState(false),
    [uid, user] = useState(""),
    [name, rename] = useState(""),
    [os, setOS] = useState<Device["platform"]>("Windows"),
    [error, warn] = useState(""),
    [action, ask] = useState<Action | null>(null),
    [reason, explain] = useState("");
  const clear = () => {
    search("");
    filter("");
    system("");
    connection("");
    setStatus("");
    setCert("");
    if (path.includes("?")) navigate("/admin/devices");
  };
  const who = (x: Asset) => users.find((a) => a.id === x.userId)!,
    d = devices.find((v) => v.id === id),
    a = d && who(d),
    history = sessions
      .filter((c) => c.deviceId === id)
      .sort((x, y) => y.startedAt.localeCompare(x.startedAt));
  const num = count(devices, uid),
    target = users.find((a) => a.id === uid);
  const rows = devices.filter(
    (x) =>
      (!q ||
        [x.name, x.certCN, x.certSerial, who(x).login, who(x).displayName]
          .join(" ")
          .toLowerCase()
          .includes(q.trim().toLowerCase())) &&
      (!owner || who(x).login === owner) &&
      (!platform || x.platform === platform) &&
      (!live || online(x) === live) &&
      (!status || status === deviceState(x)) &&
      (!cert ||
        (cert === "即将到期"
          ? expiring(x)
          : cert ===
            (x.failed ? "核验失败" : x.unissued ? "未签发" : certStatusMeta[x.certStatus].label))),
  );
  const job = d && pending(id);
  const request = (v: Asset) =>
    deviceRequests.some((r) => r.deviceId === v.id && r.status === "approved")
      ? "已批准并排队"
      : deviceRequests.some((r) => r.deviceId === v.id && r.status === "pending")
        ? "重签待审核"
        : "无";
  const createDevice = () => {
    if (!target || !active(target) || num >= 3 || pending(uid)) return;
    if (name.trim().length < 2 || devices.some((x) => x.userId === uid && x.name === name.trim()))
      return warn("名称至少 2 个字符，且不得与该用户现有设备重名。");
    const x = newAsset(uid, name.trim(), os);
    modal(false);
    clear();
    run(
      [uid, x.id],
      {
        title: "创建设备 · " + x.name,
        category: "设备",
        auditAction: "创建设备",
        auditTarget: target.login + " · " + x.id,
        auditDiff: "未登记 → 待签发",
        target: target.login + " · " + x.name,
        steps: ["核验账号与设备名额", "登记设备并记录审计"],
      },
      (op) => {
        if (op.status === "succeeded") setDevices((xs) => [x, ...xs]);
      },
    );
  };
  const submit = () => {
    if (!action || !d || !a || pending(a.id) || (!["吊销", "签发"].includes(action) && !can))
      return;
    const revoke = action === "吊销",
      download = action === "下载授权",
      replace = action === "续期" || action === "密钥轮换";
    if (
      !revoke &&
      (!active(a) || (action === "签发" && d.certStatus === "revoked" && count(devices, a.id) >= 3))
    )
      return;
    const title = action + " · " + d.name;
    const steps = download
      ? [
          "核验管理员身份与用途",
          "由独立审批人核准（演示）",
          "核验设备与证书有效性",
          "登记单次授权审计，不输出文件",
        ]
      : revoke
        ? [
            "禁用配置下载",
            "吊销设备证书",
            "发布并核验 CRL",
            "断开关联 VPN 会话",
            "核验下载限制与连接状态",
          ]
        : [
            "核验账号、设备名额及证书身份",
            action === "续期"
              ? "保留密钥并续期"
              : action === "密钥轮换"
                ? "轮换密钥并重新签发"
                : "签发独立设备证书",
            ...(replace ? ["作废旧证书、核验 CRL 并断开旧连接"] : []),
            "核验新证书与下载权限",
          ];
    ask(null);
    run(
      [a.id, d.id],
      {
        title,
        target: `${a.login} · ${d.name} · ${d.certCN} ${d.certSerial}${download ? " · " + reason : ""}`,
        category: download ? "授权审计" : "证书",
        auditAction: download ? "配置下载授权" : "证书" + action,
        auditTarget: a.login + " · " + d.id,
        auditDiff: download
          ? "单次授权已登记"
          : revoke
            ? "证书已吊销并核验 CRL"
            : "新证书已完成核验",
        steps,
      },
      (op) => {
        if (download || op.status !== "succeeded") return;
        const t = op.updatedAt;
        setDevices((xs) =>
          xs.map((x) => {
            if (x.id !== d.id) return x;
            const events = [`${fmtDateTime(t)} · ${action}`, ...(x.events ?? [])];
            if (revoke)
              return { ...x, certStatus: "revoked", failed: false, disconnected: true, events };
            const end = Math.min(
              Date.parse(a.expiresAt || "9999-01-01"),
              Date.parse(t) + 365 * 86400000,
            );
            const { events: old, history: past, ...previous } = x;
            return {
              ...x,
              unissued: false,
              failed: false,
              disconnected: true,
              certSerial: serial(),
              certStatus: end - Date.parse(t) <= 30 * 86400000 ? "expiring" : "valid",
              notBefore: t,
              notAfter: new Date(end).toISOString(),
              events,
              history: [
                ...(x.unissued ? [] : [{ ...previous, certStatus: "revoked" as const }]),
                ...(past ?? []),
              ],
            };
          }),
        );
      },
    );
  };
  const permission =
    d &&
    records(id).find(
      (o) =>
        o.category === "授权审计" &&
        o.status === "succeeded" &&
        o.target.includes(d.certSerial) &&
        !records(id).some((r) => r.category === "下载审计" && r.target === o.id),
    );
  const full = d?.certStatus === "revoked" && count(devices, d.userId) >= 3;
  const can = d && a && active(a) && valid(d) && !pending(a.id);
  return (
    <>
      <PageHeader
        title="设备与证书"
        desc="新平台独立 PKI · 每人最多 3 台有效设备。证书 CN 与本地用户名相互独立。"
        actions={
          <Button
            variant="primary"
            icon={<Plus size={16} />}
            onClick={() => {
              modal(true);
              user(users.find((x) => x.login === owner)?.id || "");
              rename("");
              warn("");
            }}
          >
            创建设备
          </Button>
        }
        meta={
          <>
            <DemoBadge />
            <Freshness at={sample} forceStale={stale} />
          </>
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
          <Filter label="全部用户" value={owner} set={filter} options={users.map((u) => u.login)} />
          <Filter label="全部平台" value={platform} set={system} options={platforms} />
          <Filter
            label="连接状态"
            value={live}
            set={connection}
            options={["在线", "离线", "未知"]}
          />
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
          key={[q, owner, platform, live, status, cert].join("|")}
          rows={rows}
          rowKey={(x) => x.id}
          pageSize={5}
          state={state === "normal" || state === "stale" ? "ready" : state}
          onRetry={() => setState("normal")}
          onRowClick={(x) => {
            select(x.id);
            setTab("设备信息");
            explain("");
          }}
          columns={[
            {
              key: "name",
              title: "设备 / 所属用户",
              sortValue: (x) => x.name,
              render: (x) => (
                <button className="text-left font-medium text-brand">
                  {x.name}
                  <span className="block text-xs text-ink-2">{who(x).login}</span>
                </button>
              ),
            },
            {
              key: "os",
              title: "类型 / 系统",
              render: (x) => (
                <>
                  {kind(x.platform)}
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
              render: (x) => (x.fixedIp ? x.fixedIp + "（演示）" : <Unverified />),
            },
            {
              key: "cert",
              title: "证书 / 到期时间",
              sortValue: (x) => x.notAfter,
              render: (x) => (
                <>
                  {pending(x.id) ? <Tag tone="brand">处理中</Tag> : <Cert d={x} />}
                  <p className="text-xs text-ink-2">{fmtDate(x.notAfter)}</p>
                </>
              ),
            },
            { key: "request", title: "申请状态", render: request },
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
                    explain("");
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
              : "申请将结束，不改变现有设备与连接。"}
            审核结果将向申请人展示，并记录操作审计。
          </Banner>
        </Modal>
      )}
      <Modal
        open={create}
        title="创建设备"
        desc="登记后须单独提交证书签发任务。已吊销的设备不占名额。"
        onClose={() => modal(false)}
        footer={
          <>
            <Button onClick={() => modal(false)}>取消</Button>
            <Button
              variant="primary"
              disabled={!uid || num >= 3 || !!pending(uid)}
              onClick={createDevice}
            >
              提交登记
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label="所属用户">
            <Select value={uid} onChange={(e) => user(e.target.value)}>
              <option value="">请选择</option>
              {users.filter(active).map((u) => (
                <option value={u.id} key={u.id}>
                  {u.login} · {u.displayName}（{count(devices, u.id)}/3）
                </option>
              ))}
            </Select>
          </Field>
          {num >= 3 && (
            <Banner tone="warn">已达到每人 3 台设备上限，请先吊销不再使用的设备证书。</Banner>
          )}
          {pending(uid) && <Banner>该用户有任务执行中，请等待核验。</Banner>}
          <Field label="设备名称" error={error}>
            <Input value={name} maxLength={20} onChange={(e) => rename(e.target.value)} />
          </Field>
          <Field label="系统平台">
            <Select value={os} onChange={(e) => setOS(e.target.value as Device["platform"])}>
              {platforms.map((p) => (
                <option key={p}>{p}</option>
              ))}
            </Select>
          </Field>
        </div>
      </Modal>
      {d && a && (
        <Drawer
          open={!openedId}
          title={d.name}
          width={620}
          subtitle={`${a.displayName} · ${a.login} · 演示数据`}
          onClose={() => {
            select("");
            if (query.has("id")) clear();
          }}
        >
          <Tabs
            tabs={["设备信息", "证书", "审计与任务"].map((key) => ({ key, label: key }))}
            value={tab}
            onChange={setTab}
          />
          <div className="mt-5 space-y-5">
            {d.failed && (
              <Banner tone="bad">上次吊销核验失败，下载已禁用。请重新提交吊销并核验。</Banner>
            )}
            {job && (
              <Banner
                action={
                  <button
                    onClick={() => {
                      select("");
                      openOp(job.id);
                    }}
                  >
                    <OpStatusTag status={job.status} />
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
                    {
                      label: "所属用户",
                      value: (
                        <Link className="text-brand" to={"/admin/users?id=" + a.id}>
                          {a.login}
                        </Link>
                      ),
                    },
                    { label: "设备名（仅本人可改）", value: d.name },
                    { label: "类型 / 平台", value: kind(d.platform) + " · " + d.platform },
                    { label: "设备状态", value: deviceState(d) },
                    {
                      label: "固定 IP",
                      value: d.fixedIp ? (
                        d.fixedIp + "（演示）"
                      ) : (
                        <Unverified note="新地址池待核实" />
                      ),
                    },
                    { label: "申请状态", value: request(d) },
                    { label: "连接状态", value: online(d) },
                    { label: "最后连接", value: fmtDateTime(d.lastSeenAt) },
                  ]}
                />
                <Freshness at={sample} forceStale={stale} />
                <h3 className="font-semibold">连接摘要</h3>
                {history.length ? (
                  <p>
                    <Link className="text-brand" to={"/admin/connections?id=" + history[0].id}>
                      查看最近会话
                    </Link>{" "}
                    · 共 {history.length} 条记录 · 累计流量{" "}
                    <Bytes value={history.reduce((sum, c) => sum + c.bytesIn + c.bytesOut, 0)} />
                  </p>
                ) : (
                  <EmptyState compact title="暂无连接记录" />
                )}
                <Button variant="primary" onClick={() => setTab("证书")}>
                  管理证书
                </Button>
              </>
            ) : tab === "审计与任务" ? (
              <Records id={id} />
            ) : (
              <>
                <h3 className="font-semibold">当前证书 · {d.name}</h3>
                {d.unissued ? (
                  <Banner>尚未签发，此设备尚不能下载配置。</Banner>
                ) : (
                  <Certificate d={d} />
                )}
                {full && <Banner tone="warn">所属用户已有 3 台设备，不能重新签发。</Banner>}
                <div className="flex flex-wrap gap-2">
                  {(Object.keys(meaning) as Action[])
                    .filter((k) => k !== "下载授权")
                    .map((k) => (
                      <Button
                        key={k}
                        variant={k === "吊销" ? "danger-outline" : "secondary"}
                        disabled={
                          !!pending(a.id) ||
                          (k === "签发"
                            ? full ||
                              !active(a) ||
                              !(
                                d.unissued ||
                                d.certStatus === "revoked" ||
                                d.certStatus === "expired"
                              )
                            : k === "吊销"
                              ? d.unissued || d.certStatus === "revoked"
                              : !can)
                        }
                        onClick={() => ask(k)}
                      >
                        {k}
                      </Button>
                    ))}
                </div>
                <Card className="space-y-3 p-4">
                  <h3 className="font-semibold">管理员配置下载</h3>
                  <p className="text-xs text-ink-2">
                    须独立授权并留存审计。仅限有效证书，演示不生成文件。
                  </p>
                  {permission && can ? (
                    <Button
                      icon={<Download size={14} />}
                      onClick={() => {
                        select("");
                        run([a.id, id], {
                          title: "模拟下载 · " + d.name,
                          target: permission.id,
                          category: "下载审计",
                          auditAction: "配置下载",
                          auditTarget: a.login + " · " + d.id,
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
                          disabled={!can}
                          value={reason}
                          onChange={(e) => explain(e.target.value)}
                        >
                          <option value="">请选择用途</option>
                          <option>本人委托协助</option>
                          <option>设备交付</option>
                        </Select>
                      </Field>
                      <Button disabled={!can || !reason} onClick={() => ask("下载授权")}>
                        申请下载授权
                      </Button>
                    </>
                  )}
                </Card>
                <h3 className="font-semibold">证书时间线</h3>
                <div className="space-y-2 border-l-2 border-brand-line pl-4 text-sm">
                  {d.events?.map((v, i) => (
                    <p key={i}>{v}</p>
                  ))}
                  {d.id === "d3" && <p>时间未知 · 吊销</p>}
                  {!d.unissued && !d.events?.some((e) => e.endsWith(" · 签发")) && (
                    <p>{fmtDateTime(d.history?.at(-1)?.notBefore || d.notBefore)} · 首次签发</p>
                  )}
                  {d.unissued && "暂无事件"}
                </div>
                <h3 className="font-semibold">历史证书</h3>
                {d.history?.length ? (
                  d.history.map((x) => <Certificate key={x.certSerial} d={x} />)
                ) : (
                  <EmptyState compact title="暂无历史证书" />
                )}
              </>
            )}
          </div>
        </Drawer>
      )}
      <ConfirmDialog
        open={!!action}
        spec={
          action && d && a
            ? {
                title: action === "下载授权" ? action : action + "设备证书",
                target: `${a.login} · ${d.name} · ${d.certCN} · ${d.certSerial || "未签发"}`,
                impact: [
                  meaning[action],
                  action === "下载授权"
                    ? "授权用途：" + reason
                    : "仅影响此设备，不改变账号登录密码。",
                ],
                danger: action === "吊销" || action === "密钥轮换",
                interruption: ["续期", "密钥轮换", "吊销"].includes(action)
                  ? "旧配置失效，现有 VPN 会话可能中断。"
                  : undefined,
                confirmLabel: "提交" + action + "任务",
              }
            : null
        }
        blocked={
          a && pending(a.id)
            ? "关联任务正在执行，请稍后重新确认。"
            : action && !["吊销", "签发"].includes(action) && !can
              ? "账号或证书不可用，请重新核对状态。"
              : undefined
        }
        onCancel={() => ask(null)}
        onConfirm={submit}
      />
    </>
  );
}
