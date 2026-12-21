import { useEffect, useState } from "react";
import { FileUp, UserPlus, KeyRound, Ban, RotateCcw } from "lucide-react";
import {
  Button,
  Card,
  DescList,
  Field,
  Input,
  PageHeader,
  SearchInput,
  Textarea,
} from "../../ds/primitives";
import { DataTable, FilterBar } from "../../ds/table";
import { Tag } from "../../ds/status";
import { Banner, EmptyState } from "../../ds/feedback";
import { Drawer, Modal, ConfirmDialog } from "../../ds/overlay";
import { fmtDateTime, daysUntil, fmtDate } from "../../lib/format";
import { Filter, Status, useInventory, type Account } from "../Inventory";
import ImportUsers from "./ImportUsers";
import {
  createUser,
  disableUser,
  resetUserPassword,
  restoreUser,
} from "../../api/admin";
import { useSystemSettings } from "../../state/systemSettings";

const usernamePattern = /^[A-Za-z][A-Za-z0-9._-]{1,31}$/;
const future = (days = 7) => new Date(Date.now() + days * 86400000).toISOString();

export default function Users() {
  const { users, devices, refresh } = useInventory();
  const settings = useSystemSettings();
  const [q, setQ] = useState("");
  const [role, setRole] = useState("");
  const [state, setState] = useState("");
  const [detail, show] = useState<Account>();
  const [createOpen, setCreateOpen] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [confirmDisable, setConfirmDisable] = useState<Account>();
  const [resetTarget, setResetTarget] = useState<Account>();
  const [resetPassword, setResetPassword] = useState("");
  const [cLogin, setCLogin] = useState("");
  const [cName, setCName] = useState("");
  const [cRole, setCRole] = useState<"admin" | "user">("user");
  const [cTemp, setCTemp] = useState(false);
  const [cDays, setCDays] = useState("7");
  const [cPassword, setCPassword] = useState("");
  const [cNote, setCNote] = useState("");
  const [defaultsApplied, setDefaultsApplied] = useState(false);

  // 账号类型与临时期限默认值来自全局策略（系统设置），加载后应用一次。
  useEffect(() => {
    if (defaultsApplied) return;
    setDefaultsApplied(true);
    setCTemp(settings.default_account_type === "temp");
    setCDays(String(settings.temp_account_default_days));
  }, [defaultsApplied, settings.default_account_type, settings.temp_account_default_days]);

  const rows = users.filter(
    (u) =>
      (!q || (u.login + u.displayName + u.note).toLowerCase().includes(q.trim().toLowerCase())) &&
      (!role || u.role === role) &&
      (!state || u.status === state),
  );
  const deviceCount = (id: string) => devices.filter((d) => d.userId === id && d.certStatus !== "revoked").length;

  const doCreate = async () => {
    if (busy) return;
    if (!usernamePattern.test(cLogin)) {
      setError("用户名需以字母开头，仅含字母、数字、点、下划线或短横线，长度 2–32");
      return;
    }
    if (cPassword.length < settings.password_min_length) {
      setError(`初始密码至少 ${settings.password_min_length} 位`);
      return;
    }
    setBusy(true);
    setError("");
    try {
      await createUser({
        username: cLogin,
        display_name: cName || cLogin,
        password: cPassword,
        role: cRole,
        temporary: cTemp,
        valid_until: cTemp ? future(Number(cDays) || settings.temp_account_default_days) : null,
        note: cNote,
      });
      await refresh();
      setCreateOpen(false);
      setCLogin(""); setCName(""); setCPassword(""); setCNote(""); setCTemp(false);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "用户创建失败");
    } finally {
      setBusy(false);
    }
  };

  const doDisable = async (u: Account) => {
    setBusy(true);
    setError("");
    try {
      await disableUser(u.id);
      await refresh();
      setConfirmDisable(undefined);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "停用失败");
    } finally {
      setBusy(false);
    }
  };

  const doRestore = async (u: Account) => {
    setBusy(true);
    setError("");
    try {
      await restoreUser(u.id);
      await refresh();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "恢复失败");
    } finally {
      setBusy(false);
    }
  };

  const doReset = async () => {
    if (!resetTarget || resetPassword.length < settings.password_min_length) return;
    setBusy(true);
    setError("");
    try {
      await resetUserPassword(resetTarget.id, resetPassword);
      await refresh();
      setResetTarget(undefined);
      setResetPassword("");
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "密码重置失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader
        title="用户管理"
        desc="管理 TunnelDeck 本地账号、角色、长期 / 临时账号与停用恢复"
        actions={
          <>
            <Button icon={<FileUp size={15} />} onClick={() => setImportOpen(true)}>
              CSV 导入
            </Button>
            <Button variant="primary" icon={<UserPlus size={15} />} onClick={() => setCreateOpen(true)}>
              新建账号
            </Button>
          </>
        }
      />
      {error && <Banner tone="bad" className="mb-4">{error}</Banner>}
      <Card>
        <FilterBar>
          <SearchInput className="w-56" placeholder="搜索用户名 / 姓名 / 备注" value={q} onChange={setQ} />
          <Filter label="全部角色" value={role} set={setRole} options={["admin", "user"]} />
          <Filter
            label="全部状态"
            value={state}
            set={setState}
            options={["active", "first_login", "disabled", "expired", "expiring"]}
          />
          <Button variant="ghost" onClick={() => { setQ(""); setRole(""); setState(""); }}>
            重置
          </Button>
        </FilterBar>
        <DataTable
          rows={rows}
          rowKey={(u) => u.id}
          state="ready"
          onRowClick={show}
          pageSize={10}
          empty={<EmptyState title="没有符合条件的账号" desc="调整筛选条件或新建账号" />}
          columns={[
            { key: "login", title: "用户名", sortValue: (u) => u.login, render: (u) => (
              <span>
                {u.login}
                <small className="block text-ink-3">{u.displayName}</small>
              </span>
            ) },
            { key: "role", title: "角色", render: (u) => (
              <Tag tone={u.role === "admin" ? "brand" : "neutral"} noIcon>
                {u.role === "admin" ? "管理员" : "普通用户"}
              </Tag>
            ) },
            { key: "type", title: "账号类型", render: (u) => (
              <span>
                {u.accountType === "temp" ? "临时" : "长期"}
                {u.expiresAt && (
                  <small className={daysUntil(u.expiresAt) < 7 ? "block text-warn" : "block text-ink-3"}>
                    {fmtDate(u.expiresAt)} 到期
                  </small>
                )}
              </span>
            ) },
            { key: "status", title: "状态", render: (u) => <Status user={u} /> },
            { key: "devices", title: "设备数", sortValue: (u) => deviceCount(u.id), render: (u) => deviceCount(u.id) + "/3" },
            {
              key: "created",
              title: "创建时间",
              sortValue: (u) => u.createdAt,
              render: (u) => fmtDateTime(u.createdAt),
            },
            {
              key: "actions",
              title: "操作",
              render: (u) => (
                <div className="flex flex-wrap gap-1.5" onClick={(e) => e.stopPropagation()}>
                  <Button size="sm" icon={<KeyRound size={13} />} onClick={() => setResetTarget(u)}>
                    重置密码
                  </Button>
                  {u.status === "disabled" ? (
                    <Button size="sm" icon={<RotateCcw size={13} />} onClick={() => void doRestore(u)}>
                      恢复
                    </Button>
                  ) : (
                    <Button size="sm" variant="danger-outline" icon={<Ban size={13} />} onClick={() => setConfirmDisable(u)}>
                      停用
                    </Button>
                  )}
                </div>
              ),
            },
          ]}
        />
      </Card>
      {detail && (
        <Drawer open onClose={() => show(undefined)} title={"账号详情 · " + detail.login} width={560}>
          <DescList
            items={[
              { label: "用户名", value: detail.login },
              { label: "姓名", value: detail.displayName },
              { label: "角色", value: detail.role === "admin" ? "管理员" : "普通用户" },
              { label: "账号类型", value: detail.accountType === "temp" ? "临时账号" : "长期账号" },
              { label: "状态", value: <Status user={detail} /> },
              { label: "有效期", value: detail.expiresAt ? fmtDate(detail.expiresAt) + " 到期" : "长期有效" },
              { label: "设备数", value: deviceCount(detail.id) + "/3" },
              { label: "创建时间", value: fmtDateTime(detail.createdAt, true) },
              { label: "备注", value: detail.note || "—" },
            ]}
          />
          <div className="mt-6 flex flex-wrap gap-2 border-t border-line pt-4">
            <Button icon={<KeyRound size={14} />} onClick={() => setResetTarget(detail)}>
              重置密码
            </Button>
            {detail.status === "disabled" ? (
              <Button icon={<RotateCcw size={14} />} onClick={() => void doRestore(detail)}>
                恢复账号
              </Button>
            ) : (
              <Button variant="danger-outline" icon={<Ban size={14} />} onClick={() => setConfirmDisable(detail)}>
                停用账号
              </Button>
            )}
          </div>
        </Drawer>
      )}
      <Modal
        open={createOpen}
        title="新建账号"
        onClose={() => setCreateOpen(false)}
        footer={
          <>
            <Button onClick={() => setCreateOpen(false)}>取消</Button>
            <Button variant="primary" loading={busy} onClick={() => void doCreate()}>
              创建
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label="用户名" required hint="以字母开头，仅含字母、数字、点、下划线或短横线">
            <Input value={cLogin} onChange={(e) => setCLogin(e.target.value)} placeholder="zhang.san" />
          </Field>
          <Field label="姓名">
            <Input value={cName} onChange={(e) => setCName(e.target.value)} placeholder="张三" />
          </Field>
          <Field label="角色">
            <select
              className="h-8 w-full rounded-md border border-line-strong bg-surface px-2.5 text-sm outline-none focus:border-brand"
              value={cRole}
              onChange={(e) => setCRole(e.target.value as "admin" | "user")}
            >
              <option value="user">普通用户</option>
              <option value="admin">管理员</option>
            </select>
          </Field>
          <Field label="账号类型" hint={`临时账号默认 ${settings.temp_account_default_days} 天到期，到期后由后台任务自动停用`}>
            <div className="flex items-center gap-4">
              <label className="flex items-center gap-2 text-sm">
                <input type="radio" className="accent-brand" checked={!cTemp} onChange={() => setCTemp(false)} />
                长期
              </label>
              <label className="flex items-center gap-2 text-sm">
                <input type="radio" className="accent-brand" checked={cTemp} onChange={() => setCTemp(true)} />
                临时
              </label>
              {cTemp && (
                <Field label="天数">
                  <Input className="w-20" value={cDays} onChange={(e) => setCDays(e.target.value)} />
                </Field>
              )}
            </div>
          </Field>
          <Field label="初始密码" required hint={`至少 ${settings.password_min_length} 位；用户首次登录时必须修改`}>
            <Input type="password" value={cPassword} onChange={(e) => setCPassword(e.target.value)} />
          </Field>
          <Field label="备注">
            <Textarea value={cNote} onChange={(e) => setCNote(e.target.value)} />
          </Field>
        </div>
      </Modal>
      <Modal
        open={!!resetTarget}
        title={"重置密码 · " + (resetTarget?.login ?? "")}
        onClose={() => setResetTarget(undefined)}
        footer={
          <>
            <Button onClick={() => setResetTarget(undefined)}>取消</Button>
            <Button variant="primary" loading={busy} disabled={resetPassword.length < settings.password_min_length} onClick={() => void doReset()}>
              重置
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Banner tone="warn">
            重置后该账号的所有会话将被吊销，用户需使用新密码登录并立即修改。新密码不会在界面中展示。
          </Banner>
          <Field label="新密码" required hint={`至少 ${settings.password_min_length} 位`}>
            <Input type="password" value={resetPassword} onChange={(e) => setResetPassword(e.target.value)} />
          </Field>
        </div>
      </Modal>
      <ConfirmDialog
        open={!!confirmDisable}
        spec={{
          title: "停用账号",
          target: confirmDisable ? confirmDisable.login + "（" + confirmDisable.displayName + "）" : "",
          impact: ["账号立即停用，所有会话被吊销。", "名下设备证书不会自动吊销，可在设备页处理。", "可随时恢复。"],
          interruption: "该用户将无法登录与连接。",
          danger: true,
          confirmLabel: "确认停用",
        }}
        onCancel={() => setConfirmDisable(undefined)}
        onConfirm={() => confirmDisable && void doDisable(confirmDisable)}
        busy={busy}
      />
      {importOpen && (
        <ImportUsers
          close={() => setImportOpen(false)}
          reset={() => {
            void refresh();
          }}
        />
      )}
    </>
  );
}
