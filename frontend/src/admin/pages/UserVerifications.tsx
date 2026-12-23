import { useEffect, useRef, useState } from "react";
import { Check, ShieldCheck, X } from "lucide-react";
import { Button, Card, PageHeader, SearchInput } from "../../ds/primitives";
import { DataTable, FilterBar } from "../../ds/table";
import { Tag } from "../../ds/status";
import { Banner, EmptyState } from "../../ds/feedback";
import { Modal } from "../../ds/overlay";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import { listVerificationRequests, reviewVerificationRequest } from "../../api/admin";
import type { ApiUserVerificationRequest } from "../../api/types";
import { useInventory } from "../Inventory";
import { useRouter } from "../../lib/router";

type StatusFilter = "" | "pending" | "approved" | "rejected";
type PendingAction = { request: ApiUserVerificationRequest; action: "approve" | "reject" };

const statusMeta: Record<string, { label: string; tone: "warn" | "ok" | "bad" }> = {
  pending: { label: "待审批", tone: "warn" },
  approved: { label: "已通过", tone: "ok" },
  rejected: { label: "已拒绝", tone: "bad" },
};

export default function UserVerifications() {
  const { path } = useRouter();
  const { refresh: refreshInventory } = useInventory();
  const linkedRequest = new URLSearchParams(path.split("?")[1] ?? "").get("request") ?? "";
  const [status, setStatus] = useState<StatusFilter>("pending");
  const [username, setUsername] = useState("");
  const [realName, setRealName] = useState("");
  const [debouncedUsername, setDebouncedUsername] = useState("");
  const [debouncedRealName, setDebouncedRealName] = useState("");
  const [items, setItems] = useState<ApiUserVerificationRequest[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [reload, setReload] = useState(0);
  const [confirm, setConfirm] = useState<PendingAction | null>(null);
  const [busy, setBusy] = useState(false);
  const handledLinkedRequest = useRef("");

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedUsername(username.trim());
      setDebouncedRealName(realName.trim());
    }, 250);
    return () => window.clearTimeout(timer);
  }, [username, realName]);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError("");
    listVerificationRequests(
      { state: status, username: debouncedUsername, real_name: debouncedRealName },
      controller.signal,
    )
      .then((result) => {
        setItems(result.items);
        if (linkedRequest && handledLinkedRequest.current !== linkedRequest) {
          const match = result.items.find((item) => item.id === linkedRequest && item.state === "pending");
          if (match) {
            handledLinkedRequest.current = linkedRequest;
            setConfirm({ request: match, action: "approve" });
          }
        }
      })
      .catch((cause) => {
        if (!controller.signal.aborted) setError(requestFailureMessage(cause, "认证申请读取失败"));
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [status, debouncedUsername, debouncedRealName, linkedRequest, reload]);

  const perform = async () => {
    if (!confirm || busy) return;
    setBusy(true);
    setError("");
    try {
      await reviewVerificationRequest(confirm.request.id, confirm.action);
      await refreshInventory();
      setConfirm(null);
      setReload((value) => value + 1);
    } catch (cause) {
      setError(requestFailureMessage(cause, "审批操作失败"));
      setConfirm(null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <PageHeader title="用户认证" desc="审批注册用户的实名认证申请。通过后账号转为已认证的长期用户并永久有效，拒绝后可修改姓名重新申请。" />
      <Card>
        {error && <div className="p-4 pb-0"><Banner tone="bad">{error}</Banner></div>}
        <div className="p-4">
          <FilterBar actions={<Button size="sm" onClick={() => setReload((value) => value + 1)}>刷新</Button>}>
            <SearchInput className="w-44" placeholder="用户名" value={username} onChange={setUsername} />
            <SearchInput className="w-44" placeholder="真实姓名" value={realName} onChange={setRealName} />
            <label className="flex items-center gap-2 text-sm text-ink-2">
              申请状态
              <select
                aria-label="申请状态"
                className="h-8 rounded-md border border-line-strong bg-surface px-2 text-sm outline-none focus:border-brand"
                value={status}
                onChange={(event) => setStatus(event.target.value as StatusFilter)}
              >
                <option value="pending">待审批</option>
                <option value="approved">已通过</option>
                <option value="rejected">已拒绝</option>
                <option value="">全部申请</option>
              </select>
            </label>
            <Button
              variant="ghost"
              onClick={() => {
                setStatus("pending");
                setUsername("");
                setRealName("");
              }}
            >
              重置
            </Button>
          </FilterBar>
          <DataTable
            rows={items}
            rowKey={(row) => row.id}
            state={loading ? "loading" : "ready"}
            pageSize={10}
            empty={<EmptyState title="暂无认证申请" desc="用户提交实名认证申请后会显示在这里" />}
            columns={[
              {
                key: "username",
                title: "用户",
                sortValue: (row) => row.username,
                render: (row) => (
                  <span className="inline-flex items-center gap-1.5">
                    <ShieldCheck size={14} className="text-brand" />
                    {row.username}
                  </span>
                ),
              },
              { key: "real_name", title: "申请真实姓名", render: (row) => row.real_name },
              {
                key: "state",
                title: "状态",
                render: (row) => {
                  const meta = statusMeta[row.state] ?? { label: row.state, tone: "warn" as const };
                  return <Tag tone={meta.tone} noIcon>{meta.label}</Tag>;
                },
              },
              { key: "created_at", title: "提交时间", render: (row) => fmtDateTime(row.created_at) },
              { key: "reviewed_at", title: "审批时间", render: (row) => (row.reviewed_at ? fmtDateTime(row.reviewed_at) : "—") },
              {
                key: "actions",
                title: "操作",
                render: (row) =>
                  row.state === "pending" ? (
                    <div className="flex gap-1.5">
                      <Button size="sm" variant="primary" icon={<Check size={13} />} onClick={() => setConfirm({ request: row, action: "approve" })}>
                        通过
                      </Button>
                      <Button size="sm" variant="danger-outline" icon={<X size={13} />} onClick={() => setConfirm({ request: row, action: "reject" })}>
                        拒绝
                      </Button>
                    </div>
                  ) : (
                    <span className="text-ink-3">已处理</span>
                  ),
              },
            ]}
          />
        </div>
      </Card>
      <Modal
        open={!!confirm}
        title={confirm?.action === "approve" ? "通过实名认证" : "拒绝实名认证"}
        onClose={() => setConfirm(null)}
        footer={
          <>
            <Button onClick={() => setConfirm(null)}>取消</Button>
            <Button variant={confirm?.action === "approve" ? "primary" : "danger-outline"} loading={busy} onClick={() => void perform()}>
              {confirm?.action === "approve" ? "确认通过" : "确认拒绝"}
            </Button>
          </>
        }
      >
        {confirm && (
          <div className="space-y-3 text-sm text-ink-2">
            <p>用户：<strong className="text-ink">{confirm.request.username}</strong></p>
            <p>申请真实姓名：<strong className="text-ink">{confirm.request.real_name}</strong></p>
            <Banner tone={confirm.action === "approve" ? "info" : "warn"}>
              {confirm.action === "approve"
                ? "通过后该账号将变为已认证的长期用户，清除有效期限制。"
                : "拒绝后该账号仍为未认证的临时用户，用户可修改真实姓名后重新申请。"}
            </Banner>
          </div>
        )}
      </Modal>
    </>
  );
}
