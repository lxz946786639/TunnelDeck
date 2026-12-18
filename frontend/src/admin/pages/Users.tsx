import { useState } from "react";
import { uuid } from "../../lib/uuid";
import { FileUp, UserPlus, ShieldCheck, ArrowUpRight } from "lucide-react";
import {
  Button,
  Card,
  Checkbox,
  DescList,
  Field,
  Input,
  PageHeader,
  SearchInput,
  Select,
  Tabs,
  Textarea,
} from "../../ds/primitives";
import { DataTable, FilterBar } from "../../ds/table";
import { accountStatusMeta, Tag, DemoBadge, OpStatusTag } from "../../ds/status";
import { Banner, EmptyState } from "../../ds/feedback";
import { Drawer, Modal, ConfirmDialog, type ConfirmSpec } from "../../ds/overlay";
import { queue, stages } from "../../state/fleet";
import { fmtDateTime, daysUntil, fmtDate } from "../../lib/format";
import { Link, useRouter } from "../../lib/router";
import { useProtoState } from "../../state/proto";
import { useOps } from "../../state/ops";
import {
  active,
  Cert,
  count,
  Filter,
  now,
  Records,
  serial,
  Status,
  useInventory,
  type Account,
} from "../Inventory";
import { useAudit } from "../../state/system";
import ImportUsers from "./ImportUsers";
import { createUser, restoreUser, resetUserPassword, updateUser } from "../../api/admin";
import { ApiClientError } from "../../api/client";

const API_MODE = import.meta.env.VITE_API_MODE === "true" && import.meta.env.VITE_DEMO_MODE !== "true";

const username = /^[A-Za-z][A-Za-z0-9._-]{1,31}$/;
const future = (days = 7) => new Date(Date.now() + days * 86400000).toISOString();
const blank = (): Account => ({
  id: uuid(),
  login: "",
  displayName: "",
  role: "user",
  status: "first_login",
  accountType: "long",
  createdAt: now(),
});
const validity = (u: Account) =>
  u.expiresAt ? (
    <span className={daysUntil(u.expiresAt) < 7 ? "text-warn" : ""}>
      {fmtDate(u.expiresAt)}
      {u.accountType === "temp" ? " · 临时" : ""}
    </span>
  ) : (
    "长期"
  );
const shut = [
  "撤销 Web 会话，阻止登录与配置下载",
  "仅处理该用户名下的用户设备：逐台断开 VPN、吊销证书，发布并核验 CRL",
  "独立设备不属于本次范围，不受用户停用、到期或恢复影响。",
];
export default function Users() {
  const { path, navigate } = useRouter(),
    { state, setState } = useProtoState(),
    { openOp, openedId } = useOps();
  const query = new URLSearchParams(path.split("?")[1]);
  const { users, setUsers, devices, setDevices, online, stale, pending, last, me, run, stop } = useInventory();
  const audit = useAudit();
  const [q, search] = useState(""),
    [role, setRole] = useState(""),
    [status, setStatus] = useState(""),
    [term, setTerm] = useState(""),
    [n, setN] = useState("");
  const [edit, setEdit] = useState<Account | null>(() => (path.includes("?new") ? blank() : null)),
    [err, error] = useState(""),
    [id, select] = useState(query.get("id") || ""),
    [tab, setTab] = useState("资料"),
    [csv, importing] = useState(false);
  const [confirm, ask] = useState<(ConfirmSpec & { go: () => void }) | null>(null);
  const clear = () => {
    if (query.has("online") || query.has("id")) navigate("/admin/users");
    search("");
    setRole("");
    setStatus("");
    setTerm("");
    setN("");
  };
  const show = (u: Account) => {
    setTab("资料");
    select(u.id);
  };
  const u = users.find((a) => a.id === id),
    own = devices.filter((d) => d.userId === id),
    requests = queue.useRows().filter((r) => r.userId === id);
  const changing = edit && users.find((a) => a.id === edit.id);
  const blocked = (a: Account) => last(a) || a.id === me;
  const resetEdit = () => {
    error("");
    setEdit(null);
    if (path.includes("?new")) navigate("/admin/users");
  };
  const [partial, simulate] = useState(false);
  const rows = users.filter(
    (a) =>
      (!q ||
        [a.login, a.displayName].some((v) => v.toLowerCase().includes(q.toLowerCase().trim()))) &&
      (!query.has("online") ||
        stale ||
        devices.some((d) => d.userId === a.id && online(d) === "在线")) &&
      (!role || a.role === role) &&
      (!status || accountStatusMeta[a.status].label === status) &&
      (!term ||
        (term === "长期"
          ? !a.expiresAt
          : term === "临时"
            ? a.accountType === "temp"
            : term === "已到期"
              ? a.status === "expired"
              : a.expiresAt && daysUntil(a.expiresAt) >= 0 && daysUntil(a.expiresAt) < 7)) &&
      (!n || n === `${count(devices, a.id)} 台`),
  );
  const save = () => {
    if (!edit) return;
    const a = { ...edit, login: edit.login.trim(), displayName: edit.displayName.trim() };
    if (!username.test(a.login))
      return error("用户名须以字母开头，使用 2–32 位字母、数字、点、短横线或下划线。");
    if (
      users.some((x) => x.id !== a.id && x.login.toLowerCase() === a.login.toLowerCase()) ||
      pending("name:" + a.login.toLowerCase())
    )
      return error("用户名重复或已在创建队列中。");
    if (!a.displayName) return error("请填写显示名。");
    if (a.accountType === "temp" && !a.expiresAt) return error("请设置临时账号到期时间。");
    const expired = !!a.expiresAt && Date.parse(a.expiresAt) <= Date.now();
    if (expired && (!changing || !active(a))) return error("请设置未来的到期时间。");
    if (changing && blocked(changing) && (a.role !== "admin" || a.expiresAt))
      return error("不能降低当前或最后一位管理员的权限，也不能设置到期时间。");
    const title = changing ? "编辑用户" : "创建用户";
    const impacts = [
      `角色：${changing ? changing.role + " → " : ""}${a.role}；有效期：${a.expiresAt ? fmtDateTime(a.expiresAt) : "长期"}`,
    ];
    if (!changing) impacts.push("创建本地账号，首次登录须改密。不会自动签发设备证书。");
    if (a.expiresAt) impacts.push("到期处理：", ...shut);
    if (changing && a.role !== changing.role) impacts.push("角色变更将撤销原有 Web 会话。");
    ask({
      title,
      target: `${a.login} · ${a.displayName}`,
      impact: impacts,
      danger: expired || (!!changing && a.role !== changing.role),
      interruption: expired
        ? "已到期，将立即提交停用任务。"
        : a.expiresAt
          ? "到期后当前连接将中断。"
          : changing && a.role !== changing.role
            ? "需要重新登录。"
            : undefined,
      confirmLabel: "确认提交",
      go: () => {
        resetEdit();
        select("");
        clear();
        if (expired) return stop(a, true);
        if (API_MODE) {
          const request = changing
            ? updateUser(a.id, { display_name: a.displayName, role: a.role, valid_until: a.expiresAt ?? null, note: a.note })
            : createUser({ username: a.login, display_name: a.displayName, password: "TunnelDeck#2026", role: a.role, temporary: a.accountType === "temp", valid_until: a.expiresAt ?? null, note: a.note });
          void request
            .then((result) => {
              const mapped: Account = {
                id: result.user.id,
                login: result.user.username,
                displayName: result.user.display_name,
                role: result.user.role,
                accountType: result.user.account_type,
                expiresAt: result.user.valid_until,
                status: result.user.state as Account["status"],
                createdAt: result.user.created_at,
                note: result.user.note,
              };
              setUsers((xs) => (changing ? xs.map((x) => (x.id === mapped.id ? mapped : x)) : [mapped, ...xs]));
            })
            .catch((err) => {
              error(err instanceof ApiClientError ? err.message : "保存失败，请重试");
            });
          return;
        }
        run(
          [a.id, "name:" + a.login.toLowerCase()],
          {
            title: `${title} · ${a.login}`,
            auditAction: changing && changing.role !== a.role ? "角色调整" : title,
            auditDiff: `角色 ${changing?.role ?? "无"} → ${a.role}；有效期 ${a.expiresAt ? fmtDateTime(a.expiresAt) : "长期"}`,
            target: a.login,
            category: "账号",
            steps: [
              "校验用户名、有效期与管理员保护",
              title,
              ...(changing && a.role !== changing.role ? ["撤销旧会话"] : []),
              "核验本地账号并记录审计",
            ],
          },
          (op) => {
            if (op.status === "succeeded")
              setUsers((xs) =>
                changing
                  ? xs.map((x) =>
                      x.id === a.id
                        ? { ...a, revokedAt: changing.role !== a.role ? now() : x.revokedAt }
                        : x,
                    )
                  : [a, ...xs],
              );
          },
        );
      },
    });
  };
  const action = (a: Account, kind: string) => {
    const disable = kind === "停用",
      restore = kind === "恢复",
      reset = kind === "重置密码",
      list = devices.filter((d) => d.userId === a.id && d.certStatus !== "revoked"),
      restoreTargets = devices.filter((d) => d.userId === a.id);
    if ((disable && blocked(a)) || pending(a.id)) return;
    simulate(false);
    ask({
      title: reset ? "重置登录密码" : kind + "账号",
      target: `${a.login} · ${a.displayName}`,
      impact: disable
        ? [...shut, `涉及 ${list.length} 台设备：${list.map((d) => d.name).join("、") || "无"}`]
        : restore
          ? [
              "恢复本地登录权限；已到期临时账号延长 7 天。",
              `仅重新签发仍归属该用户的 ${restoreTargets.length} 台设备，并沿用设备当前路由/DNS策略。`,
              "独立设备不受本次恢复影响。",
            ]
          : [
              "仅重置本地登录密码，不影响 VPN 证书。",
              "撤销 Web 会话，下次登录强制修改密码。原型不生成或展示密码。",
            ],
      interruption: disable
        ? "该用户的 Web 会话与 VPN 连接将被断开。"
        : reset
          ? "其他会话将退出。"
          : undefined,
      danger: !restore,
      confirmLabel: "提交" + kind + "任务",
      go: () => {
        select("");
        if (disable) return stop(a, false);
        if (API_MODE) {
          const request = restore ? restoreUser(a.id) : resetUserPassword(a.id, "TunnelDeck#2026");
          void request
            .then(() => {
              setUsers((xs) =>
                xs.map((x) =>
                  x.id === a.id
                    ? {
                        ...x,
                        revokedAt: now(),
                        status: restore && !x.changeOnRestore ? "active" : "first_login",
                        changeOnRestore: undefined,
                        expiresAt:
                          restore && x.expiresAt && Date.parse(x.expiresAt) <= Date.now()
                            ? future()
                            : x.expiresAt,
                      }
                    : x,
                ),
              );
            })
            .catch((err) => {
              error(err instanceof ApiClientError ? err.message : "操作失败，请重试");
            });
          return;
        }
        run(
          [a.id],
          {
            title: `${kind} · ${a.login}`,
            auditAction: reset ? "密码重置" : "恢复账号",
            auditDiff: reset
              ? "旧会话已撤销，下次登录必须改密"
              : "账号恢复，仅重新签发归属该用户的设备并沿用当前路由/DNS策略",
            category: "账号",
            target: a.login,
            steps: restore
              ? [
                  "核验账号与归属设备",
                  "恢复本地账号",
                  `逐台重新签发 ${restoreTargets.length} 台用户设备并沿用当前路由/DNS策略`,
                  "核验 CCD / CRL / 配置下载状态",
                  "确认独立设备不在本次范围",
                ]
              : ["重置本地登录凭据", "撤销 Web 会话", "核验首次改密标记"],
            items: restore
              ? restoreTargets.map((d) => `${d.name} · ${d.certCN || "未签发"} · 当前策略沿用`)
              : undefined,
            itemsStep: restore ? 2 : undefined,
          },
          (op) => {
            if (op.status === "succeeded" || op.status === "partially_failed")
              setUsers((xs) =>
                xs.map((x) =>
                  x.id === a.id
                    ? {
                        ...x,
                        revokedAt: now(),
                        status: restore && !x.changeOnRestore ? "active" : "first_login",
                        changeOnRestore: undefined,
                        expiresAt:
                          restore && x.expiresAt && Date.parse(x.expiresAt) <= Date.now()
                            ? future()
                            : x.expiresAt,
                      }
                    : x,
                ),
              );
            if (restore && (op.status === "succeeded" || op.status === "partially_failed")) {
              const t = op.updatedAt;
              setDevices((xs) =>
                xs.map((d) => {
                  const i = restoreTargets.findIndex((target) => target.id === d.id);
                  if (i < 0 || op.items?.[i]?.status === "failed") return d;
                  const policy =
                    d.policies?.find((p) => p.version === d.issuedPolicy) ?? d.policies?.[0];
                  const end = Math.min(
                    Date.parse(a.expiresAt || "9999-01-01"),
                    Date.parse(t) + 365 * 86400000,
                  );
                  return {
                    ...d,
                    unissued: false,
                    failed: false,
                    disconnected: true,
                    certSerial: serial(),
                    certStatus: end - Date.parse(t) <= 30 * 86400000 ? "expiring" : "valid",
                    notBefore: t,
                    notAfter: new Date(end).toISOString(),
                    configReady: true,
                    issuedPolicy: policy?.version ?? d.issuedPolicy,
                    appliedPolicy: policy?.version ?? d.appliedPolicy,
                    events: [
                      `${fmtDateTime(t)} · 恢复后重新签发，沿用策略${policy ? ` v${policy.version}` : ""}`,
                      ...(d.events ?? []),
                    ],
                  };
                }),
              );
            }
          },
        );
      },
    });
  };
  const canPartial =
    confirm?.title === "停用账号" && own.filter((d) => d.certStatus !== "revoked").length > 1;
  const buttons = (a: Account) => {
    const job = pending(a.id);
    return job ? (
      <button onClick={() => openOp(job.id)}>
        <OpStatusTag status={job.status} />
      </button>
    ) : (
      <div className="flex flex-wrap gap-2">
        <Button size="sm" onClick={() => setEdit(a)}>
          编辑
        </Button>
        {active(a) ? (
          <>
            <Button disabled={a.id === me} size="sm" onClick={() => action(a, "重置密码")}>
              重置密码
            </Button>
            <Button
              size="sm"
              variant="danger-outline"
              disabled={blocked(a)}
              onClick={() => action(a, "停用")}
            >
              停用
            </Button>
          </>
        ) : (
          <Button size="sm" disabled={own.some((d) => d.failed)} onClick={() => action(a, "恢复")}>
            恢复
          </Button>
        )}
      </div>
    );
  };
  return (
    <>
      <PageHeader
        title="用户管理"
        desc="管理 TunnelDeck 本地账号。账号与设备证书分别管理。"
        actions={
          <>
            <Button icon={<FileUp size={15} />} onClick={() => importing(true)}>
              CSV 导入
            </Button>
            <Button
              variant="primary"
              icon={<UserPlus size={15} />}
              onClick={() => setEdit(blank())}
            >
              创建用户
            </Button>
          </>
        }
      />
      <Card className="overflow-hidden">
        <FilterBar>
          {query.has("online") && (
            <span className="text-sm text-ink-2">
              {stale ? "采集过期，在线状态未知，显示全部" : "仅在线用户"}
            </span>
          )}
          <SearchInput value={q} onChange={search} placeholder="搜索用户名 / 姓名" />
          <Filter label="全部角色" options={["admin", "user"]} value={role} set={setRole} />
          <Filter
            label="全部状态"
            options={Object.values(accountStatusMeta).map((m) => m.label)}
            value={status}
            set={setStatus}
          />
          <Filter
            label="有效期"
            options={["长期", "临时", "7 天内到期", "已到期"]}
            value={term}
            set={setTerm}
          />
          <Filter label="设备数" options={["0 台", "1 台", "2 台", "3 台"]} value={n} set={setN} />
          <Button variant="ghost" onClick={clear}>
            重置
          </Button>
        </FilterBar>
        <DataTable<Account>
          key={[q, role, status, term, n].join("|")}
          rows={rows}
          pageSize={5}
          state={state === "normal" || state === "stale" ? "ready" : state}
          onRetry={() => setState("normal")}
          rowKey={(a) => a.id}
          onRowClick={show}
          columns={[
            {
              key: "login",
              title: "用户名",
              sortValue: (a) => a.login,
              render: (a) => <button className="font-medium text-brand">{a.login}</button>,
            },
            { key: "displayName", title: "姓名" },
            {
              key: "role",
              title: "角色",
              render: (a) => (
                <Tag noIcon tone={a.role === "admin" ? "brand" : "neutral"}>
                  {a.role}
                </Tag>
              ),
            },
            { key: "status", title: "状态", render: (a) => <Status user={a} /> },
            {
              key: "term",
              title: "有效期",
              sortValue: (a) => a.expiresAt || "9999",
              render: validity,
            },
            {
              key: "num",
              title: "设备数",
              sortValue: (a) => count(devices, a.id),
              render: (a) => `${count(devices, a.id)} / 3`,
            },
            {
              key: "createdAt",
              title: "创建时间",
              sortValue: (a) => a.createdAt,
              render: (a) => fmtDateTime(a.createdAt),
            },
            {
              key: "last",
              title: "最近登录",
              sortValue: (a) => a.lastLoginAt || "",
              render: (a) => fmtDateTime(a.lastLoginAt),
            },
            {
              key: "action",
              title: "操作",
              render: (a) => (
                <div onClick={(e) => e.stopPropagation()} className="flex items-center gap-3">
                  <button className="text-brand" onClick={() => show(a)}>
                    详情
                  </button>
                  <button
                    className="text-brand disabled:text-ink-3"
                    disabled={!!pending(a.id)}
                    onClick={() => setEdit(a)}
                  >
                    编辑
                  </button>
                </div>
              ),
            },
          ]}
        />
      </Card>
      <p className="mt-4 flex items-center gap-2 text-xs text-ink-2">
        <ShieldCheck size={16} />
        管理员保护：不可停用或降权最后一位管理员；当前账号不允许自停用或自降权。
        <DemoBadge />
      </p>
      {u && (
        <Drawer
          open={!openedId}
          onClose={() => (query.has("id") ? navigate("/admin/users") : select(""))}
          title={u.displayName + " · " + u.login}
          subtitle={<Status user={u} />}
          footer={buttons(u)}
        >
          <Tabs
            tabs={["资料", "设备摘要", "申请", "操作记录"].map((key) => ({ key, label: key }))}
            value={tab}
            onChange={setTab}
          />
          <div className="mt-5 space-y-4">
            {blocked(u) && (
              <Banner tone="info">
                {last(u)
                  ? "最后一位管理员，不可停用、降权或设置到期时间。"
                  : "当前管理员不可停用、重置自身密码或降权。"}
              </Banner>
            )}
            {own.some((d) => d.failed) && (
              <Banner tone="bad">
                部分设备未通过核验，下载已限制。请在设备详情中重新提交吊销，核验后方可恢复。
              </Banner>
            )}
            {tab === "资料" ? (
              <DescList
                items={[
                  { label: "本地用户名", value: u.login },
                  { label: "姓名", value: u.displayName },
                  { label: "角色", value: u.role },
                  { label: "有效期", value: u.expiresAt ? fmtDateTime(u.expiresAt) : "长期" },
                  { label: "最近登录", value: fmtDateTime(u.lastLoginAt) },
                  { label: "创建时间", value: fmtDateTime(u.createdAt) },
                  { label: "设备名额", value: `${count(devices, id)} / 3` },
                  { label: "备注", value: u.note || "—" },
                ]}
              />
            ) : tab === "设备摘要" ? (
              <>
                <p className="text-xs text-ink-2">仅显示归属该用户的设备，不含独立设备。</p>
                {own.length ? (
                  own.map((d) => (
                    <Link
                      key={d.id}
                      className="flex items-center justify-between border-b border-line py-2"
                      to={"/admin/devices?id=" + d.id}
                    >
                      {d.name} · {d.platform}
                      <Cert d={d} />
                      <ArrowUpRight size={15} />
                    </Link>
                  ))
                ) : (
                  <EmptyState />
                )}
              </>
            ) : tab === "申请" ? (
              requests.length ? (
                requests.map((r) => (
                  <Card key={r.id} className="p-4">
                    {r.deviceName} · {r.kind === "reissue" ? "重签" : "新增设备"} ·{" "}
                    {stages[r.status]}
                    <p className="text-sm text-ink-2">
                      {r.reason} · {fmtDateTime(r.createdAt)}
                    </p>
                  </Card>
                ))
              ) : (
                <EmptyState />
              )
            ) : (
              <>
                <Records id={id} />
                <h3 className="font-semibold">账号审计 · 只读</h3>
                {audit
                  .filter((x) => x.actor === u.login || x.target === u.login)
                  .map((x) => (
                    <div className="border-b border-line pb-2 text-sm" key={x.request + x.at}>
                      {x.actor} · {x.action} · {x.result}
                      <p className="text-xs text-ink-2">
                        {fmtDateTime(x.at, true)} · {x.request}
                      </p>
                    </div>
                  ))}
              </>
            )}
          </div>
        </Drawer>
      )}
      {edit && (
        <Modal
          open
          onClose={resetEdit}
          title={changing ? "编辑用户" : "创建用户"}
          desc="仅创建本地身份，不导入密码或私钥。"
          footer={
            <>
              <Button onClick={resetEdit}>取消</Button>
              <Button variant="primary" onClick={save}>
                保存
              </Button>
            </>
          }
        >
          <div className="space-y-4">
            <Field
              required
              label="本地用户名"
              hint={changing ? "用户名创建后不可修改。" : "2–32 位，字母开头，可包含数字和 . _ -"}
            >
              <Input
                value={edit.login}
                disabled={!!changing}
                onChange={(e) => setEdit({ ...edit, login: e.target.value })}
              />
            </Field>
            <Field required label="显示名">
              <Input
                maxLength={40}
                value={edit.displayName}
                onChange={(e) => setEdit({ ...edit, displayName: e.target.value })}
              />
            </Field>
            <Field
              label="角色"
              hint={
                changing && blocked(changing)
                  ? "管理员保护已开启，不能停用、降权或设置到期时间。"
                  : undefined
              }
            >
              <Select
                value={edit.role}
                disabled={!!changing && blocked(changing)}
                onChange={(e) => setEdit({ ...edit, role: e.target.value as Account["role"] })}
              >
                <option>user</option>
                <option>admin</option>
              </Select>
            </Field>
            <Checkbox
              disabled={!!changing && blocked(changing)}
              checked={edit.accountType === "temp"}
              label="临时账号（默认 7 天）"
              onChange={(v) =>
                setEdit({
                  ...edit,
                  accountType: v ? "temp" : "long",
                  expiresAt: v ? future() : undefined,
                })
              }
            />
            <Field
              label="有效期（北京时间）"
              hint={
                edit.accountType === "temp" ? "到期时自动提交停用任务。" : "长期有效，不设到期日。"
              }
            >
              {edit.accountType === "temp" ? (
                <Input
                  type="datetime-local"
                  value={edit.expiresAt ? fmtDateTime(edit.expiresAt).replace(" ", "T") : ""}
                  onChange={(e) =>
                    setEdit({
                      ...edit,
                      expiresAt: e.target.value
                        ? new Date(e.target.value + ":00+08:00").toISOString()
                        : undefined,
                    })
                  }
                />
              ) : (
                <Input disabled value="长期" />
              )}
            </Field>
            <Field label="备注">
              <Textarea
                maxLength={200}
                value={edit.note || ""}
                placeholder="仅填写非敏感信息"
                onChange={(e) => setEdit({ ...edit, note: e.target.value })}
              />
            </Field>
            {err && <Banner tone="bad">{err}</Banner>}
          </div>
        </Modal>
      )}
      <ConfirmDialog
        open={!!confirm}
        spec={
          confirm && {
            ...confirm,
            note: canPartial ? (
              <Checkbox
                checked={partial}
                onChange={simulate}
                label="演示数据：模拟第 2 台设备核验失败"
              />
            ) : undefined,
          }
        }
        onCancel={() => ask(null)}
        onConfirm={() => {
          if (partial && canPartial && u) {
            select("");
            stop(u, false, true);
          } else confirm?.go();
          ask(null);
        }}
      />
      {csv && <ImportUsers close={() => importing(false)} reset={clear} />}
    </>
  );
}
