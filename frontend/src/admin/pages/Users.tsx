import { useEffect, useRef, useState } from "react";
import {
  FileUp,
  UserPlus,
  KeyRound,
  Ban,
  Pencil,
  RotateCcw,
  Trash2,
  CalendarPlus,
  RefreshCcw,
} from "lucide-react";
import {
  Button,
  Card,
  DescList,
  Field,
  Input,
  PageHeader,
  SearchInput,
  Tabs,
  Textarea,
} from "../../ds/primitives";
import { DataTable, FilterBar } from "../../ds/table";
import { Tag } from "../../ds/status";
import { Banner, EmptyState } from "../../ds/feedback";
import { Drawer, Modal, ConfirmDialog } from "../../ds/overlay";
import { fmtDateTime, daysUntil, fmtDate, requestFailureMessage } from "../../lib/format";
import { accountSourceLabel } from "../../lib/account";
import {
  Filter,
  Status,
  normalCertificateCount,
  tempCertificateCount,
  useInventory,
  type Account,
} from "../Inventory";
import ImportUsers from "./ImportUsers";
import UserVerifications from "./UserVerifications";
import {
  createUser,
  deleteUser,
  disableUser,
  resetUserPassword,
  restoreUser,
  renewUser,
  listVerificationRequests,
  updateUser,
  type UpdateUserInput,
} from "../../api/admin";
import { useSystemSettings } from "../../state/systemSettings";
import { useOps } from "../../state/ops";
import { useRouter } from "../../lib/router";
import { startVisiblePolling } from "../../lib/requests";

const usernamePattern = /^[A-Za-z][A-Za-z0-9._-]{1,31}$/;
const future = (days = 7) => new Date(Date.now() + days * 86400000).toISOString();

export default function Users() {
  const { users, certificates, refresh } = useInventory();
  const { openOp, upsertOperation, setCenterOpen } = useOps();
  const settings = useSystemSettings();
  const [q, setQ] = useState("");
  const [role, setRole] = useState("");
  const [state, setState] = useState("");
  const { path, navigate } = useRouter();
  const query = new URLSearchParams(path.split("?")[1] ?? "");
  const tab: "accounts" | "verifications" =
    query.get("tab") === "verifications" ? "verifications" : "accounts";
  const linkedUser = query.get("user") ?? "";
  const [pendingVerificationCount, setPendingVerificationCount] = useState(0);
  const [verificationRefreshKey, setVerificationRefreshKey] = useState(0);
  const [pendingCountRefreshKey, setPendingCountRefreshKey] = useState(0);
  const [detailId, setDetailId] = useState<string>();
  const detail = users.find((u) => u.id === detailId);
  const show = (u?: Account) => setDetailId(u?.id);
  const handledLinkedUser = useRef("");
  const [createOpen, setCreateOpen] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [confirmDisable, setConfirmDisable] = useState<Account>();
  const [confirmDelete, setConfirmDelete] = useState<Account>();
  const [editTarget, setEditTarget] = useState<Account>();
  const [eName, setEName] = useState("");
  const [eNote, setENote] = useState("");
  const [eRealName, setERealName] = useState("");
  const [eVerified, setEVerified] = useState(false);
  const [resetTarget, setResetTarget] = useState<Account>();
  const [resetPassword, setResetPassword] = useState("");
  const [renewTarget, setRenewTarget] = useState<Account>();
  const [renewDays, setRenewDays] = useState("");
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

  useEffect(() => {
    const controller = new AbortController();
    listVerificationRequests({ state: "pending", limit: 100 }, controller.signal)
      .then((result) => {
        if (!controller.signal.aborted) setPendingVerificationCount(result.items.length);
      })
      .catch(() => {
        // Keep the last known count; opening the verification tab shows its own error.
      });
    return () => controller.abort();
  }, [verificationRefreshKey, pendingCountRefreshKey]);

  // 待审核计数徽标在页面可见时每 60 秒静默刷新。
  useEffect(() => {
    const stopPolling = startVisiblePolling(
      () => setPendingCountRefreshKey((value) => value + 1),
      60_000,
    );
    return stopPolling;
  }, []);

  useEffect(() => {
    if (!linkedUser || handledLinkedUser.current === linkedUser) return;
    const target = users.find((u) => u.id === linkedUser);
    if (target) {
      handledLinkedUser.current = linkedUser;
      setDetailId(target.id);
    }
  }, [linkedUser, users]);

  const rows = users.filter(
    (u) =>
      (!q ||
        (u.login + u.displayName + (u.realName || "") + accountSourceLabel(u.source) + u.note)
          .toLowerCase()
          .includes(q.trim().toLowerCase())) &&
      (!role || u.role === role) &&
      (!state || u.status === state),
  );
  const normalLimit = settings.certificate_limit_per_user;
  const tempLimit = settings.temp_cert_limit_per_user ?? 1;
  const goTab = (next: "accounts" | "verifications") => {
    setError("");
    setDetailId(undefined);
    navigate(next === "verifications" ? "/admin/users?tab=verifications" : "/admin/users");
  };

  const refreshCurrent = () => {
    if (tab === "verifications") setVerificationRefreshKey((value) => value + 1);
    else void refresh();
  };

  const canRenew = (u: Account) =>
    u.accountType === "temp" &&
    (u.status === "active" || u.status === "first_login") &&
    !!u.expiresAt &&
    Date.parse(u.expiresAt) > Date.now() &&
    !u.deletePending;
  const renewalDays = /^\d+$/.test(renewDays.trim()) ? Number(renewDays.trim()) : NaN;
  const renewalValid =
    Number.isInteger(renewalDays) && renewalDays >= 1 && renewalDays <= 3650 && !!renewTarget;
  const currentExpiryMs = renewTarget?.expiresAt ? Date.parse(renewTarget.expiresAt) : NaN;
  const renewalPreview =
    renewalValid && Number.isFinite(currentExpiryMs)
      ? new Date(currentExpiryMs + renewalDays * 86400000)
      : null;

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
      setCLogin("");
      setCName("");
      setCPassword("");
      setCNote("");
      setCTemp(false);
    } catch (cause) {
      setError(requestFailureMessage(cause, "用户创建失败"));
    } finally {
      setBusy(false);
    }
  };

  const openRenew = (u: Account) => {
    setRenewTarget(u);
    setRenewDays(String(settings.temp_account_default_days));
    setError("");
  };

  const doRenew = async () => {
    if (!renewTarget || !renewalValid || busy) return;
    setBusy(true);
    setError("");
    try {
      await renewUser(renewTarget.id, renewalDays);
      setRenewTarget(undefined);
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "账号续期失败"));
    } finally {
      setBusy(false);
    }
  };

  const openEdit = (u: Account) => {
    setEditTarget(u);
    setEName(u.displayName);
    setENote(u.note);
    setERealName(u.realName || "");
    setEVerified(!!u.verified);
    setError("");
  };

  const doEdit = async () => {
    if (!editTarget) return;
    const name = eName.trim();
    if (!name || Array.from(name).length > 64) {
      setError("姓名长度必须为 1–64 位");
      return;
    }
    if (Array.from(eRealName.trim()).length > 64) {
      setError("真实姓名不能超过 64 位");
      return;
    }
    const input: UpdateUserInput = { display_name: name, note: eNote };
    if (eRealName.trim() !== (editTarget.realName || "")) input.real_name = eRealName.trim();
    if (eVerified !== !!editTarget.verified) input.verified = eVerified;
    setBusy(true);
    setError("");
    try {
      await updateUser(editTarget.id, input);
      setEditTarget(undefined);
      show(undefined);
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "资料更新失败"));
    } finally {
      setBusy(false);
    }
  };

  const doDisable = async (u: Account) => {
    setBusy(true);
    setError("");
    try {
      const result = await disableUser(u.id);
      const now = new Date().toISOString();
      upsertOperation({
        id: result.operation_id,
        title: "停用账号",
        category: "账号",
        target: u.login,
        initiator: "管理员",
        createdAt: now,
        updatedAt: now,
        status: "queued",
        currentStep: 0,
        attempts: 0,
        steps: [],
      });
      openOp(result.operation_id);
      setCenterOpen(true);
      setConfirmDisable(undefined);
      show(undefined);
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "停用任务创建失败"));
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
      setError(requestFailureMessage(cause, "恢复失败"));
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
      setError(requestFailureMessage(cause, "密码重置失败"));
    } finally {
      setBusy(false);
    }
  };

  const doDelete = async (u: Account) => {
    setBusy(true);
    setError("");
    try {
      const result = await deleteUser(u.id);
      const now = new Date().toISOString();
      upsertOperation({
        id: result.operation_id,
        title: "删除用户",
        category: "账号",
        target: u.login,
        initiator: "管理员",
        createdAt: now,
        updatedAt: now,
        status: "queued",
        currentStep: 0,
        attempts: 0,
        steps: [],
      });
      openOp(result.operation_id);
      setCenterOpen(true);
      setConfirmDelete(undefined);
      show(undefined);
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "用户删除任务创建失败"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader
        title="用户管理"
        desc="管理本地账号、角色、账号来源、有效期、实名认证审批与停用恢复"
        actions={
          <>
            <Button icon={<RefreshCcw size={15} />} onClick={refreshCurrent}>
              刷新
            </Button>
            <Button icon={<Trash2 size={15} />} onClick={() => navigate("/admin/ops?tab=trash")}>
              回收站
            </Button>
            <Button icon={<FileUp size={15} />} onClick={() => setImportOpen(true)}>
              CSV 导入
            </Button>
            <Button
              variant="primary"
              icon={<UserPlus size={15} />}
              onClick={() => setCreateOpen(true)}
            >
              新建账号
            </Button>
          </>
        }
      />
      {error && (
        <Banner tone="bad" className="mb-4">
          {error}
        </Banner>
      )}
      <div className="mb-5 overflow-auto">
        <Tabs
          className="min-w-max"
          tabs={[
            { key: "accounts", label: "账号列表", count: users.length },
            { key: "verifications", label: "认证申请", count: pendingVerificationCount },
          ]}
          value={tab}
          onChange={goTab}
        />
      </div>
      {tab === "accounts" ? (
        <Card>
          <FilterBar>
            <SearchInput
              className="w-64"
              placeholder="搜索用户名 / 姓名 / 来源 / 备注"
              value={q}
              onChange={setQ}
            />
            <Filter
              label="全部角色"
              value={role}
              set={setRole}
              options={[
                { value: "admin", label: "管理员" },
                { value: "user", label: "普通用户" },
              ]}
            />
            <Filter
              label="全部状态"
              value={state}
              set={setState}
              options={["active", "first_login", "disabled", "expired", "expiring"]}
            />
            <Button
              variant="ghost"
              onClick={() => {
                setQ("");
                setRole("");
                setState("");
              }}
            >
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
              {
                key: "login",
                title: "用户名",
                sortValue: (u) => u.login,
                render: (u) => (
                  <span>
                    {u.login}
                    <small className="block text-ink-3">{u.displayName}</small>
                  </span>
                ),
              },
              {
                key: "role",
                title: "角色",
                render: (u) => (
                  <Tag tone={u.role === "admin" ? "brand" : "neutral"} noIcon>
                    {u.role === "admin" ? "管理员" : "普通用户"}
                  </Tag>
                ),
              },
              { key: "source", title: "账号来源", render: (u) => accountSourceLabel(u.source) },
              {
                key: "verified",
                title: "认证",
                render: (u) => (
                  <Tag tone={u.verified ? "ok" : "neutral"} noIcon>
                    {u.verified ? "已认证" : "未认证"}
                  </Tag>
                ),
              },
              {
                key: "type",
                title: "账号类型",
                render: (u) => (
                  <span>
                    {u.accountType === "temp" ? "临时" : "长期"}
                    {u.expiresAt && (
                      <small
                        className={
                          daysUntil(u.expiresAt) < 7 ? "block text-warn" : "block text-ink-3"
                        }
                      >
                        {fmtDate(u.expiresAt)} 到期
                      </small>
                    )}
                  </span>
                ),
              },
              { key: "status", title: "状态", render: (u) => <Status user={u} /> },
              {
                key: "certificates",
                title: "证书额度",
                sortValue: (u) => normalCertificateCount(certificates, u.id),
                render: (u) => (
                  <span>
                    普通 {normalCertificateCount(certificates, u.id)}/{normalLimit}
                    <small className="block text-ink-3">
                      临时 {tempCertificateCount(certificates, u.id)}/{tempLimit}
                    </small>
                  </span>
                ),
              },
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
                    {canRenew(u) && (
                      <Button
                        size="sm"
                        icon={<CalendarPlus size={13} />}
                        onClick={() => openRenew(u)}
                      >
                        续期
                      </Button>
                    )}
                    {!u.deletePending && (
                      <Button
                        size="sm"
                        icon={<KeyRound size={13} />}
                        onClick={() => setResetTarget(u)}
                      >
                        重置密码
                      </Button>
                    )}
                    {u.role === "admin" ? null : (
                      <>
                        {u.deletePending ? (
                          <>
                            <Tag tone="warn" noIcon>
                              删除待处理
                            </Tag>
                            <Button
                              size="sm"
                              icon={<RotateCcw size={13} />}
                              onClick={() => void doRestore(u)}
                            >
                              恢复
                            </Button>
                          </>
                        ) : u.status === "disabled" ? (
                          <Button
                            size="sm"
                            icon={<RotateCcw size={13} />}
                            onClick={() => void doRestore(u)}
                          >
                            恢复
                          </Button>
                        ) : (
                          <Button
                            size="sm"
                            variant="danger-outline"
                            icon={<Ban size={13} />}
                            onClick={() => setConfirmDisable(u)}
                          >
                            停用
                          </Button>
                        )}
                        <Button
                          size="sm"
                          variant="danger-outline"
                          icon={<Trash2 size={13} />}
                          onClick={() => setConfirmDelete(u)}
                        >
                          {u.deletePending ? "重试删除" : "删除"}
                        </Button>
                      </>
                    )}
                  </div>
                ),
              },
            ]}
          />
        </Card>
      ) : (
        <UserVerifications
          refreshKey={verificationRefreshKey}
          onChanged={() => setPendingCountRefreshKey((value) => value + 1)}
        />
      )}
      {detail && (
        <Drawer
          open
          onClose={() => show(undefined)}
          title={"账号详情 · " + detail.login}
          width={560}
        >
          <DescList
            items={[
              { label: "用户名", value: detail.login },
              { label: "显示姓名", value: detail.displayName },
              { label: "真实姓名", value: detail.realName || "—" },
              { label: "认证状态", value: detail.verified ? "已认证" : "未认证" },
              { label: "账号来源", value: accountSourceLabel(detail.source) },
              { label: "角色", value: detail.role === "admin" ? "管理员" : "普通用户" },
              { label: "账号类型", value: detail.accountType === "temp" ? "临时账号" : "长期账号" },
              { label: "状态", value: <Status user={detail} /> },
              {
                label: "有效期",
                value: detail.expiresAt ? fmtDate(detail.expiresAt) + " 到期" : "长期有效",
              },
              {
                label: "普通证书",
                value: `${normalCertificateCount(certificates, detail.id)}/${normalLimit}`,
              },
              {
                label: "临时证书",
                value: `${tempCertificateCount(certificates, detail.id)}/${tempLimit}`,
              },
              { label: "创建时间", value: fmtDateTime(detail.createdAt, true) },
              { label: "备注", value: detail.note || "—" },
            ]}
          />
          <div className="mt-6 flex flex-wrap gap-2 border-t border-line pt-4">
            <Button icon={<Pencil size={14} />} onClick={() => openEdit(detail)}>
              编辑资料
            </Button>
            {canRenew(detail) && (
              <Button icon={<CalendarPlus size={14} />} onClick={() => openRenew(detail)}>
                续期
              </Button>
            )}
            {!detail.deletePending && (
              <Button icon={<KeyRound size={14} />} onClick={() => setResetTarget(detail)}>
                重置密码
              </Button>
            )}
            {detail.role === "admin" ? null : (
              <>
                {detail.deletePending ? (
                  <>
                    <Tag tone="warn" noIcon>
                      删除待处理
                    </Tag>
                    <Button icon={<RotateCcw size={14} />} onClick={() => void doRestore(detail)}>
                      恢复账号
                    </Button>
                  </>
                ) : detail.status === "disabled" ? (
                  <Button icon={<RotateCcw size={14} />} onClick={() => void doRestore(detail)}>
                    恢复账号
                  </Button>
                ) : (
                  <Button
                    variant="danger-outline"
                    icon={<Ban size={14} />}
                    onClick={() => setConfirmDisable(detail)}
                  >
                    停用账号
                  </Button>
                )}
                <Button
                  variant="danger-outline"
                  icon={<Trash2 size={14} />}
                  onClick={() => setConfirmDelete(detail)}
                >
                  {detail.deletePending ? "重试删除" : "删除账号"}
                </Button>
              </>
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
            <Input
              value={cLogin}
              onChange={(e) => setCLogin(e.target.value)}
              placeholder="zhang.san"
            />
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
          <Field
            label="账号类型"
            hint={`临时账号默认 ${settings.temp_account_default_days} 天到期，到期后由后台任务自动停用`}
          >
            <div className="flex items-center gap-4">
              <label className="flex items-center gap-2 text-sm">
                <input
                  type="radio"
                  className="accent-brand"
                  checked={!cTemp}
                  onChange={() => setCTemp(false)}
                />
                长期
              </label>
              <label className="flex items-center gap-2 text-sm">
                <input
                  type="radio"
                  className="accent-brand"
                  checked={cTemp}
                  onChange={() => setCTemp(true)}
                />
                临时
              </label>
              {cTemp && (
                <Field label="天数">
                  <Input
                    className="w-20"
                    value={cDays}
                    onChange={(e) => setCDays(e.target.value)}
                  />
                </Field>
              )}
            </div>
          </Field>
          <Field
            label="初始密码"
            required
            hint={`至少 ${settings.password_min_length} 位；用户首次登录时必须修改`}
          >
            <Input
              type="password"
              value={cPassword}
              onChange={(e) => setCPassword(e.target.value)}
            />
          </Field>
          <Field label="备注">
            <Textarea value={cNote} onChange={(e) => setCNote(e.target.value)} />
          </Field>
        </div>
      </Modal>
      <Modal
        open={!!renewTarget}
        title={"临时账号续期 · " + (renewTarget?.login ?? "")}
        onClose={() => setRenewTarget(undefined)}
        footer={
          <>
            <Button onClick={() => setRenewTarget(undefined)}>取消</Button>
            <Button
              variant="primary"
              loading={busy}
              disabled={!renewalValid}
              onClick={() => void doRenew()}
            >
              确认续期
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          {error && <Banner tone="bad">{error}</Banner>}
          <DescList
            cols={1}
            items={[
              {
                label: "当前到期时间",
                value: renewTarget?.expiresAt ? fmtDateTime(renewTarget.expiresAt, true) : "—",
              },
              {
                label: "续期后到期时间",
                value: renewalPreview
                  ? fmtDateTime(renewalPreview.toISOString(), true)
                  : "请输入有效天数",
              },
            ]}
          />
          <Field
            label="续期天数"
            required
            hint={`1–3650 天；在当前到期时间基础上累加，默认 ${settings.temp_account_default_days} 天`}
          >
            <Input
              inputMode="numeric"
              value={renewDays}
              onChange={(e) => {
                setRenewDays(e.target.value);
                setError("");
              }}
            />
          </Field>
          <Banner tone="info">
            续期只延长临时账号有效期，不修改证书、会话或认证状态；对应到期提醒将自动消除。
          </Banner>
        </div>
      </Modal>
      <Modal
        open={!!resetTarget}
        title={"重置密码 · " + (resetTarget?.login ?? "")}
        onClose={() => setResetTarget(undefined)}
        footer={
          <>
            <Button onClick={() => setResetTarget(undefined)}>取消</Button>
            <Button
              variant="primary"
              loading={busy}
              disabled={resetPassword.length < settings.password_min_length}
              onClick={() => void doReset()}
            >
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
            <Input
              type="password"
              value={resetPassword}
              onChange={(e) => setResetPassword(e.target.value)}
            />
          </Field>
        </div>
      </Modal>
      <Modal
        open={!!editTarget}
        title={"编辑资料 · " + (editTarget?.login ?? "")}
        onClose={() => setEditTarget(undefined)}
        footer={
          <>
            <Button onClick={() => setEditTarget(undefined)}>取消</Button>
            <Button variant="primary" loading={busy} onClick={() => void doEdit()}>
              保存
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label="显示姓名" required hint="1–64 位">
            <Input value={eName} maxLength={64} onChange={(e) => setEName(e.target.value)} />
          </Field>
          <Field label="真实姓名" hint="最多 64 位；可由管理员直接维护">
            <Input
              value={eRealName}
              maxLength={64}
              onChange={(e) => setERealName(e.target.value)}
            />
          </Field>
          <Field label="认证状态" hint="认证状态仅由管理员维护，门户不可直接修改">
            <select
              className="h-8 w-full rounded-md border border-line-strong bg-surface px-2.5 text-sm outline-none focus:border-brand"
              value={eVerified ? "verified" : "unverified"}
              onChange={(e) => setEVerified(e.target.value === "verified")}
            >
              <option value="unverified">未认证</option>
              <option value="verified">已认证</option>
            </select>
          </Field>
          <Field label="备注" hint="留空时保留原备注">
            <Textarea value={eNote} onChange={(e) => setENote(e.target.value)} />
          </Field>
        </div>
      </Modal>
      <ConfirmDialog
        open={!!confirmDisable}
        spec={{
          title: "停用账号",
          target: confirmDisable
            ? confirmDisable.login + "（" + confirmDisable.displayName + "）"
            : "",
          impact: [
            "账号立即停用，所有会话被吊销。",
            "名下所有有效证书将被后台任务逐张吊销、断开连接并发布 CRL。",
            "恢复账号后证书需重新申请。",
          ],
          interruption: "证书或 CRL 操作失败时，账号保持停用，任务可在任务中心查看。",
          danger: true,
          confirmLabel: "确认停用",
        }}
        onCancel={() => setConfirmDisable(undefined)}
        onConfirm={() => confirmDisable && void doDisable(confirmDisable)}
        busy={busy}
      />
      <ConfirmDialog
        open={!!confirmDelete}
        spec={{
          title: "删除用户及其证书",
          target: confirmDelete
            ? confirmDelete.login + "（" + confirmDelete.displayName + "）"
            : "",
          impact: [
            "账号将立即停用并吊销全部登录会话。",
            "名下证书凭据立即停用；后台逐张吊销有效证书、断开连接并发布 CRL。",
            "完成后用户和证书进入回收站；恢复的证书保持停用，需重新签发证书。",
          ],
          interruption:
            "证书或 CRL 操作失败时，账号和证书保持停用并留在普通列表，任务可在运维管理中查看。",
          danger: true,
          confirmLabel: "提交删除任务",
        }}
        onCancel={() => setConfirmDelete(undefined)}
        onConfirm={() => confirmDelete && void doDelete(confirmDelete)}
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
