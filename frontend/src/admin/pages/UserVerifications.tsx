import { useEffect, useMemo, useRef, useState } from "react";
import { Check, ClipboardCheck, ShieldCheck, X } from "lucide-react";
import { Button, Card, DescList, Field, SearchInput, Textarea } from "../../ds/primitives";
import { DataTable, FilterBar } from "../../ds/table";
import { Tag } from "../../ds/status";
import { Banner, EmptyState } from "../../ds/feedback";
import { Modal } from "../../ds/overlay";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import { accountSourceLabel } from "../../lib/account";
import { listVerificationRequests, reviewVerificationRequest } from "../../api/admin";
import type { ApiUserVerificationRequest } from "../../api/types";
import { useInventory } from "../Inventory";
import { useRouter } from "../../lib/router";
import { startVisiblePolling } from "../../lib/requests";

type StatusFilter = "" | "pending" | "approved" | "rejected";
type ReviewDecision = "" | "approve" | "reject";

// 认证申请队列在页面可见时每 60 秒静默刷新，及时出现新申请。
const VERIFICATION_POLL_INTERVAL_MS = 60_000;

const MAX_REVIEW_NOTE_LENGTH = 500;

const statusMeta: Record<string, { label: string; tone: "warn" | "ok" | "bad" }> = {
  pending: { label: "待审批", tone: "warn" },
  approved: { label: "已通过", tone: "ok" },
  rejected: { label: "已拒绝", tone: "bad" },
};

const accountStateLabels: Record<string, string> = {
  active: "正常",
  first_login: "待首次改密",
  disabled: "已停用",
  expired: "已到期",
  expiring: "到期处理中",
  disabling: "停用处理中",
};

type UserVerificationsProps = {
  refreshKey?: number;
  onChanged?: () => void;
};

export default function UserVerifications({ refreshKey = 0, onChanged }: UserVerificationsProps) {
  const { path } = useRouter();
  const { refresh: refreshInventory } = useInventory();
  const linkedRequest = new URLSearchParams(path.split("?")[1] ?? "").get("request") ?? "";
  const [status, setStatus] = useState<StatusFilter>(linkedRequest ? "" : "pending");
  const [username, setUsername] = useState("");
  const [realName, setRealName] = useState("");
  const [debouncedUsername, setDebouncedUsername] = useState("");
  const [debouncedRealName, setDebouncedRealName] = useState("");
  const [items, setItems] = useState<ApiUserVerificationRequest[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [reload, setReload] = useState(0);
  const [reviewTarget, setReviewTarget] = useState<ApiUserVerificationRequest | null>(null);
  const [decision, setDecision] = useState<ReviewDecision>("");
  const [reviewNote, setReviewNote] = useState("");
  const [reviewError, setReviewError] = useState("");
  const [linkedMissing, setLinkedMissing] = useState(false);
  const [busy, setBusy] = useState(false);
  const handledLinkedRequest = useRef("");
  const silentReload = useRef(false);
  useEffect(() => {
    if (linkedRequest) setStatus("");
  }, [linkedRequest]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedUsername(username.trim());
      setDebouncedRealName(realName.trim());
    }, 250);
    return () => window.clearTimeout(timer);
  }, [username, realName]);

  useEffect(() => {
    const controller = new AbortController();
    const silent = silentReload.current;
    silentReload.current = false;
    // 轮询触发的刷新不显示骨架屏，避免列表每 60 秒闪烁。
    if (!silent) setLoading(true);
    setError("");
    listVerificationRequests(
      {
        state: linkedRequest && handledLinkedRequest.current !== linkedRequest ? "" : status,
        username: debouncedUsername,
        real_name: debouncedRealName,
      },
      controller.signal,
    )
      .then((result) => {
        setItems(result.items);
        if (linkedRequest && handledLinkedRequest.current !== linkedRequest) {
          const match = result.items.find((item) => item.id === linkedRequest);
          handledLinkedRequest.current = linkedRequest;
          setLinkedMissing(!match);
          if (match && match.state === "pending") {
            setReviewTarget(match);
            setDecision("");
            setReviewNote("");
            setReviewError("");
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
  }, [status, debouncedUsername, debouncedRealName, linkedRequest, reload, refreshKey]);

  useEffect(() => {
    const stopPolling = startVisiblePolling(() => {
      silentReload.current = true;
      setReload((value) => value + 1);
    }, VERIFICATION_POLL_INTERVAL_MS);
    return stopPolling;
  }, []);

  const openReview = (request: ApiUserVerificationRequest) => {
    setReviewTarget(request);
    setDecision("");
    setReviewNote("");
    setReviewError("");
  };

  const closeReview = () => {
    if (busy) return;
    setReviewTarget(null);
    setReviewError("");
  };

  const normalizedNote = reviewNote.trim();
  const noteLength = Array.from(normalizedNote).length;
  const noteTooLong = noteLength > MAX_REVIEW_NOTE_LENGTH;
  const rejectNoteMissing = decision === "reject" && normalizedNote === "";
  const canSubmitReview =
    !!reviewTarget && decision !== "" && !noteTooLong && !rejectNoteMissing && !busy;

  const perform = async () => {
    if (!reviewTarget || busy) return;
    if (decision === "") {
      setReviewError("请选择通过或拒绝");
      return;
    }
    if (rejectNoteMissing) {
      setReviewError("拒绝认证申请时必须填写审批意见");
      return;
    }
    if (noteTooLong) {
      setReviewError("审批意见不能超过 500 个字符");
      return;
    }
    setBusy(true);
    setReviewError("");
    try {
      await reviewVerificationRequest(reviewTarget.id, decision, normalizedNote);
      await refreshInventory();
      setReviewTarget(null);
      setDecision("");
      setReviewNote("");
      setReload((value) => value + 1);
      onChanged?.();
    } catch (cause) {
      setReviewError(requestFailureMessage(cause, "审批操作失败"));
    } finally {
      setBusy(false);
    }
  };

  const displayItems = useMemo(() => {
    if (!linkedRequest) return items;
    return [...items].sort(
      (a, b) => Number(b.id === linkedRequest) - Number(a.id === linkedRequest),
    );
  }, [items, linkedRequest]);

  return (
    <>
      <Card>
        {error && (
          <div className="p-4 pb-0">
            <Banner tone="bad">{error}</Banner>
          </div>
        )}
        {linkedMissing && (
          <div className="p-4 pb-0">
            <Banner tone="warn">对应认证申请记录不存在或已被清理，仅保留通知历史。</Banner>
          </div>
        )}
        <div className="p-4">
          <FilterBar>
            <SearchInput
              className="w-44"
              placeholder="用户名"
              value={username}
              onChange={setUsername}
            />
            <SearchInput
              className="w-44"
              placeholder="真实姓名"
              value={realName}
              onChange={setRealName}
            />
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
            rows={displayItems}
            rowKey={(row) => row.id}
            rowClassName={(row) => (row.id === linkedRequest ? "bg-brand-soft/40" : undefined)}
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
                  return (
                    <Tag tone={meta.tone} noIcon>
                      {meta.label}
                    </Tag>
                  );
                },
              },
              {
                key: "review_note",
                title: "审批意见",
                render: (row) =>
                  row.review_note ? (
                    <span className="block max-w-64 truncate" title={row.review_note}>
                      {row.review_note}
                    </span>
                  ) : (
                    "—"
                  ),
              },
              {
                key: "created_at",
                title: "提交时间",
                render: (row) => fmtDateTime(row.created_at),
              },
              {
                key: "reviewed_at",
                title: "审批时间",
                render: (row) => (row.reviewed_at ? fmtDateTime(row.reviewed_at) : "—"),
              },
              {
                key: "actions",
                title: "操作",
                render: (row) =>
                  row.state === "pending" ? (
                    <Button
                      size="sm"
                      variant="primary"
                      icon={<ClipboardCheck size={13} />}
                      onClick={() => openReview(row)}
                    >
                      审批
                    </Button>
                  ) : (
                    <span className="text-ink-3">已处理</span>
                  ),
              },
            ]}
          />
        </div>
      </Card>
      <Modal
        open={!!reviewTarget}
        width={640}
        title="实名认证审批"
        desc={reviewTarget ? `${reviewTarget.username} 的实名认证申请` : undefined}
        onClose={closeReview}
        footer={
          <>
            <Button disabled={busy} onClick={closeReview}>
              取消
            </Button>
            <Button
              variant={decision === "reject" ? "danger-outline" : "primary"}
              loading={busy}
              disabled={!canSubmitReview}
              onClick={() => void perform()}
            >
              {decision === "approve"
                ? "确认通过"
                : decision === "reject"
                  ? "确认拒绝"
                  : "请选择审批决定"}
            </Button>
          </>
        }
      >
        {reviewTarget && (
          <div className="space-y-4">
            <DescList
              cols={2}
              items={[
                { label: "用户名", value: reviewTarget.username || "—" },
                { label: "显示姓名", value: reviewTarget.display_name || "—" },
                { label: "账号来源", value: accountSourceLabel(reviewTarget.source || "manual") },
                { label: "角色", value: reviewTarget.role === "admin" ? "管理员" : "普通用户" },
                {
                  label: "账号类型",
                  value: reviewTarget.account_type === "temp" ? "临时账号" : "长期账号",
                },
                {
                  label: "账号状态",
                  value:
                    accountStateLabels[reviewTarget.account_state] ??
                    (reviewTarget.account_state || "—"),
                },
                {
                  label: "账号有效期",
                  value: reviewTarget.valid_until
                    ? fmtDateTime(reviewTarget.valid_until, true)
                    : "长期有效",
                },
                { label: "提交时间", value: fmtDateTime(reviewTarget.created_at, true) },
                { label: "申请真实姓名", value: reviewTarget.real_name || "—" },
              ]}
            />
            <Field label="审批决定" required>
              <div role="radiogroup" aria-label="审批决定" className="grid grid-cols-2 gap-2">
                <button
                  type="button"
                  role="radio"
                  aria-checked={decision === "approve"}
                  onClick={() => {
                    setDecision("approve");
                    setReviewError("");
                  }}
                  className={`flex min-h-10 items-center justify-center gap-1.5 rounded-md border text-sm transition-colors ${
                    decision === "approve"
                      ? "border-brand bg-brand-soft font-medium text-brand"
                      : "border-line-strong bg-surface text-ink-2 hover:border-brand"
                  }`}
                >
                  <Check size={15} />
                  通过
                </button>
                <button
                  type="button"
                  role="radio"
                  aria-checked={decision === "reject"}
                  onClick={() => {
                    setDecision("reject");
                    setReviewError("");
                  }}
                  className={`flex min-h-10 items-center justify-center gap-1.5 rounded-md border text-sm transition-colors ${
                    decision === "reject"
                      ? "border-bad-line bg-bad-soft font-medium text-bad"
                      : "border-line-strong bg-surface text-ink-2 hover:border-bad"
                  }`}
                >
                  <X size={15} />
                  拒绝
                </button>
              </div>
            </Field>
            {decision === "approve" && (
              <Banner tone="info">
                通过后账号将转为已认证的长期用户，清除有效期限制并取消账号到期告警。
              </Banner>
            )}
            {decision === "reject" && (
              <Banner tone="warn">
                拒绝后账号仍为未认证的临时用户，审批意见将在门户申请端展示，用户可修改后重新申请。
              </Banner>
            )}
            <Field
              label="审批意见"
              required={decision === "reject"}
              hint={
                decision === "reject"
                  ? "拒绝时必须填写，最多 500 个字符，将展示在门户申请端"
                  : "可选，最多 500 个字符；填写后会在门户申请端展示"
              }
              error={
                rejectNoteMissing
                  ? "拒绝认证申请时必须填写审批意见"
                  : noteTooLong
                    ? "审批意见不能超过 500 个字符"
                    : null
              }
            >
              <Textarea
                value={reviewNote}
                maxLength={MAX_REVIEW_NOTE_LENGTH}
                rows={4}
                disabled={busy}
                placeholder={
                  decision === "reject"
                    ? "请说明拒绝原因，例如：真实姓名与证件信息不一致"
                    : "可填写审批备注，例如：身份信息核对一致"
                }
                onChange={(event) => {
                  setReviewNote(event.target.value);
                  setReviewError("");
                }}
              />
              <p className="mt-1 text-right text-[11px] text-ink-3">
                {noteLength}/{MAX_REVIEW_NOTE_LENGTH}
              </p>
            </Field>
            {reviewError && <Banner tone="bad">{reviewError}</Banner>}
          </div>
        )}
      </Modal>
    </>
  );
}
