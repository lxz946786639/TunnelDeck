import { useEffect, useMemo, useState } from "react";
import {
  BadgeCheck,
  Bell,
  ChevronLeft,
  ChevronRight,
  Inbox,
  ListChecks,
  MonitorSmartphone,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { PageHeader, Button, Tabs, Select } from "../../ds/primitives";
import { EmptyState, ErrorState, Skeleton } from "../../ds/feedback";
import { Tag } from "../../ds/status";
import { ConfirmDialog, useToast } from "../../ds/overlay";
import { useNotifications } from "../state/notifications";
import {
  notificationKind,
  notificationStateMeta,
  notificationTarget,
  type NotificationKind,
} from "../state/notification-target";
import { useRouter } from "../../lib/router";
import { useOps } from "../../state/ops";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import { cx } from "../../ds/cx";
import type { ApiNotification, ApiNotificationPage } from "../../api/types";
import { listNotifications, type NotificationQuery } from "../../api/admin";

const PAGE_SIZES = [20, 50] as const;
type PageSize = (typeof PAGE_SIZES)[number];

const emptyPage: ApiNotificationPage = {
  items: [],
  unread_count: 0,
  total: 0,
  counts: { all: 0, certificate_request: 0, user_verification: 0, alert: 0, operation: 0 },
};

const kindMeta: Record<
  NotificationKind,
  { label: string; icon: typeof Bell; tone: "brand" | "warn" | "bad" }
> = {
  certificate_request: { label: "签发申请", icon: MonitorSmartphone, tone: "brand" },
  user_verification: { label: "认证申请", icon: BadgeCheck, tone: "brand" },
  alert: { label: "告警", icon: Bell, tone: "warn" },
  operation: { label: "任务", icon: ListChecks, tone: "bad" },
};

function paginationItems(current: number, total: number): Array<number | "ellipsis"> {
  if (total <= 5) return Array.from({ length: total }, (_, index) => index + 1);
  const wanted = new Set(
    [1, total, current - 1, current, current + 1].filter((page) => page >= 1 && page <= total),
  );
  const sorted = [...wanted].sort((a, b) => a - b);
  const items: Array<number | "ellipsis"> = [];
  sorted.forEach((page, index) => {
    if (index > 0 && page - sorted[index - 1] > 1) items.push("ellipsis");
    items.push(page);
  });
  return items;
}
export default function Notifications() {
  const { navigate } = useRouter();
  const { openRemoteOp } = useOps();
  const toast = useToast();
  const { unreadCount, version, refresh, markRead, markAllRead, remove, clearResolved } =
    useNotifications();
  const [typeFilter, setTypeFilter] = useState<"all" | NotificationKind>("all");
  const [statusFilter, setStatusFilter] = useState<"all" | "active" | "resolved">("all");
  const [pageSize, setPageSize] = useState<PageSize>(20);
  const [offset, setOffset] = useState(0);
  const [page, setPage] = useState<ApiNotificationPage>(emptyPage);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<ApiNotification | null>(null);
  const [clearOpen, setClearOpen] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError("");
    const query: NotificationQuery = {
      type: typeFilter,
      status: statusFilter,
      limit: pageSize,
      offset,
    };
    listNotifications(query, controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return;
        setPage(result);
        setLoading(false);
      })
      .catch((cause) => {
        if (controller.signal.aborted) return;
        setError(requestFailureMessage(cause, "通知读取失败"));
        setLoading(false);
      });
    return () => controller.abort();
  }, [typeFilter, statusFilter, pageSize, offset, version]);

  useEffect(() => {
    if (loading || page.items.length > 0 || offset === 0) return;
    if (page.total === 0) {
      setOffset(0);
      return;
    }
    const lastOffset = Math.max(0, Math.floor((page.total - 1) / pageSize) * pageSize);
    if (lastOffset !== offset) setOffset(lastOffset);
  }, [loading, page.items.length, page.total, pageSize, offset]);

  const changeType = (value: "all" | NotificationKind) => {
    setTypeFilter(value);
    setOffset(0);
  };

  const changeStatus = (value: "all" | "active" | "resolved") => {
    setStatusFilter(value);
    setOffset(0);
  };

  const changePageSize = (value: PageSize) => {
    setPageSize(value);
    setOffset(0);
  };

  const open = async (item: ApiNotification) => {
    if (!item.read_at) await markRead(item.id);
    if (notificationKind(item.type) === "operation") {
      const id = item.key.split(":")[1] ?? "";
      const ok = await openRemoteOp(id);
      if (!ok) toast({ tone: "bad", title: "任务记录不存在", desc: "对应任务已不存在或已被清理" });
      return;
    }
    const target = notificationTarget(item);
    if (target) navigate(target);
  };

  const doDelete = async () => {
    if (!deleteTarget) return;
    setBusy(true);
    await remove(deleteTarget.id);
    setBusy(false);
    setDeleteTarget(null);
  };

  const doClear = async () => {
    setBusy(true);
    setOffset(0);
    await clearResolved();
    setBusy(false);
    setClearOpen(false);
  };

  const rangeStart = page.total === 0 ? 0 : offset + 1;
  const rangeEnd = offset + page.items.length;
  const totalPages = Math.max(1, Math.ceil(page.total / pageSize));
  const currentPage = Math.min(totalPages, Math.floor(offset / pageSize) + 1);
  const pages = useMemo(() => paginationItems(currentPage, totalPages), [currentPage, totalPages]);
  const showClear = statusFilter !== "active";
  return (
    <>
      <PageHeader
        title="通知中心"
        desc="统一查看申请审批、告警处理与后台任务通知，已处理记录保留为历史"
      />

      <div className="overflow-hidden rounded-lg border border-line bg-surface shadow-card">
        <div className="px-2 pt-1 sm:px-4">
          <Tabs
            value={typeFilter}
            onChange={(value) => changeType(value as "all" | NotificationKind)}
            tabs={[
              { key: "all", label: "全部", count: page.counts.all },
              {
                key: "certificate_request",
                label: "签发申请",
                count: page.counts.certificate_request,
              },
              { key: "user_verification", label: "认证申请", count: page.counts.user_verification },
              { key: "alert", label: "告警", count: page.counts.alert },
              { key: "operation", label: "任务", count: page.counts.operation },
            ]}
          />
        </div>

        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line px-4 py-3">
          <div className="flex flex-wrap items-center gap-2">
            <Select
              aria-label="通知状态"
              value={statusFilter}
              onChange={(event) =>
                changeStatus(event.target.value as "all" | "active" | "resolved")
              }
              className="w-32"
            >
              <option value="all">全部状态</option>
              <option value="active">待处理</option>
              <option value="resolved">已处理</option>
            </Select>
            <Button size="sm" disabled={unreadCount === 0} onClick={() => void markAllRead()}>
              全部已读
            </Button>
            {showClear && (
              <Button
                size="sm"
                variant="ghost"
                icon={<Trash2 className="size-3.5" />}
                disabled={busy}
                onClick={() => setClearOpen(true)}
              >
                清理已处理
              </Button>
            )}
          </div>
          <div className="flex items-center gap-2 text-xs text-ink-3">
            <span>
              当前未读{" "}
              <strong className={cx("font-semibold", unreadCount > 0 ? "text-bad" : "text-ink-2")}>
                {unreadCount}
              </strong>
            </span>
            <Button
              size="sm"
              variant="ghost"
              icon={<RefreshCw className="size-3.5" />}
              onClick={() => void refresh()}
            >
              刷新
            </Button>
          </div>
        </div>

        <div className="overflow-x-auto">
          <table className="w-full table-fixed text-sm">
            <thead>
              <tr className="border-b border-line bg-subtle/60 text-left text-[11px] font-medium text-ink-3">
                <th className="hidden w-[132px] px-4 py-2 font-medium md:table-cell">类型</th>
                <th className="px-3 py-2 font-medium sm:px-4">通知内容</th>
                <th className="hidden w-[116px] px-3 py-2 font-medium sm:table-cell">状态</th>
                <th className="w-[112px] px-2 py-2 text-right font-medium sm:w-[168px] sm:px-4">
                  时间
                </th>
                <th className="w-12 px-2 py-2 text-right font-medium sm:w-14 sm:px-4">操作</th>
              </tr>
            </thead>
            <tbody aria-busy={loading && page.items.length === 0}>
              {error ? (
                <tr>
                  <td colSpan={5} className="px-4 py-8">
                    <ErrorState
                      title="通知读取失败"
                      desc={error}
                      compact
                      onRetry={() => void refresh()}
                    />
                  </td>
                </tr>
              ) : loading && page.items.length === 0 ? (
                Array.from({ length: 5 }).map((_, index) => (
                  <tr
                    key={`skeleton-${index}`}
                    className="h-[54px] border-b border-line last:border-0"
                  >
                    <td className="hidden px-4 py-3 md:table-cell">
                      <Skeleton className="h-3 w-16" />
                    </td>
                    <td className="px-3 py-3 sm:px-4">
                      <Skeleton className="h-3.5 w-2/5" />
                      <Skeleton className="mt-2 h-3 w-3/4" />
                    </td>
                    <td className="hidden px-3 py-3 sm:table-cell">
                      <Skeleton className="h-5 w-14 rounded-full" />
                    </td>
                    <td className="px-2 py-3 sm:px-4">
                      <Skeleton className="ml-auto h-3 w-20" />
                    </td>
                    <td className="px-2 py-3 sm:px-4">
                      <Skeleton className="ml-auto size-4" />
                    </td>
                  </tr>
                ))
              ) : page.items.length === 0 ? (
                <tr>
                  <td colSpan={5} className="px-4 py-10">
                    <EmptyState
                      icon={<Inbox className="size-5" />}
                      title="暂无通知"
                      desc="当前筛选条件下没有通知记录"
                    />
                  </td>
                </tr>
              ) : (
                page.items.map((item) => {
                  const kind = notificationKind(item.type);
                  const meta = kindMeta[kind];
                  const stateMeta = notificationStateMeta(item);
                  const unread = !item.read_at;
                  const Icon = meta.icon;
                  const timeTitle = [
                    "最近活动：" + fmtDateTime(item.activity_at, true),
                    "创建：" + fmtDateTime(item.created_at, true),
                    item.resolved_at ? "处理：" + fmtDateTime(item.resolved_at, true) : "",
                    item.read_at ? "已读：" + fmtDateTime(item.read_at, true) : "",
                  ]
                    .filter(Boolean)
                    .join(" · ");
                  return (
                    <tr
                      key={item.id}
                      tabIndex={0}
                      aria-label={item.title + "，" + stateMeta.label}
                      onClick={() => void open(item)}
                      onKeyDown={(event) => {
                        if (event.target !== event.currentTarget) return;
                        if (event.key === "Enter" || event.key === " ") {
                          event.preventDefault();
                          void open(item);
                        }
                      }}
                      className={cx(
                        "cursor-pointer border-b border-line transition-colors last:border-0 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-brand",
                        unread ? "bg-brand-soft/40 hover:bg-brand-soft/60" : "hover:bg-subtle",
                      )}
                    >
                      <td className="hidden px-4 py-3 md:table-cell">
                        <span className="inline-flex items-center gap-1.5 text-xs text-ink-2">
                          <Icon className={cx("size-3.5", unread ? "text-brand" : "text-ink-3")} />
                          {meta.label}
                        </span>
                      </td>
                      <td className="px-3 py-2.5 sm:px-4">
                        <div className="flex min-w-0 items-center gap-1.5">
                          {unread && (
                            <span
                              className="size-1.5 shrink-0 rounded-full bg-bad"
                              aria-label="未读"
                            />
                          )}
                          <span
                            title={item.title}
                            className={cx(
                              "truncate text-[13px] leading-5",
                              unread ? "font-semibold text-ink" : "text-ink-2",
                            )}
                          >
                            {item.title}
                          </span>
                        </div>
                        <div className="mt-0.5 truncate text-xs text-ink-3" title={item.summary}>
                          {item.summary}
                        </div>
                        <div className="mt-1 flex flex-wrap items-center gap-1.5 md:hidden">
                          <span className="inline-flex items-center gap-1 text-[11px] text-ink-3">
                            <Icon className="size-3" />
                            {meta.label}
                          </span>
                          <Tag className="sm:hidden" tone={stateMeta.tone} noIcon>
                            {stateMeta.label}
                          </Tag>
                        </div>
                      </td>
                      <td className="hidden px-3 py-3 sm:table-cell">
                        <Tag tone={stateMeta.tone} noIcon>
                          {stateMeta.label}
                        </Tag>
                      </td>
                      <td
                        className="px-2 py-3 text-right text-[11px] leading-5 text-ink-3 sm:px-4 sm:text-xs"
                        title={timeTitle}
                      >
                        {fmtDateTime(item.activity_at, true)}
                      </td>
                      <td className="px-2 py-3 text-right sm:px-4">
                        {item.status === "resolved" && (
                          <button
                            type="button"
                            onClick={(event) => {
                              event.stopPropagation();
                              setDeleteTarget(item);
                            }}
                            aria-label={"删除通知：" + item.title}
                            title="删除通知"
                            className="rounded p-1.5 text-ink-3 transition-colors hover:bg-bad-soft hover:text-bad"
                          >
                            <Trash2 className="size-3.5" />
                          </button>
                        )}
                      </td>
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>
        {page.total > 0 && (
          <div className="flex flex-wrap items-center justify-between gap-3 border-t border-line px-4 py-3 text-xs text-ink-3">
            <span>
              共 {page.total} 条，当前第 {rangeStart}–{rangeEnd} 条
            </span>
            <div className="flex flex-wrap items-center gap-2">
              <div className="flex items-center gap-1">
                <button
                  type="button"
                  disabled={loading || offset === 0}
                  onClick={() => setOffset(Math.max(0, offset - pageSize))}
                  className="inline-flex h-7 items-center gap-0.5 rounded px-1.5 transition-colors hover:bg-subtle hover:text-ink disabled:pointer-events-none disabled:opacity-40"
                >
                  <ChevronLeft className="size-3.5" />
                  上一页
                </button>
                {pages.map((pageNumber, index) =>
                  pageNumber === "ellipsis" ? (
                    <span key={`ellipsis-${index}`} className="px-1 text-ink-3">
                      …
                    </span>
                  ) : (
                    <button
                      key={pageNumber}
                      type="button"
                      aria-current={pageNumber === currentPage ? "page" : undefined}
                      onClick={() => setOffset((pageNumber - 1) * pageSize)}
                      className={cx(
                        "size-7 rounded border text-xs transition-colors",
                        pageNumber === currentPage
                          ? "border-brand bg-brand-soft/40 font-medium text-brand"
                          : "border-transparent text-ink-2 hover:border-line-strong hover:bg-subtle hover:text-ink",
                      )}
                    >
                      {pageNumber}
                    </button>
                  ),
                )}
                <button
                  type="button"
                  disabled={loading || rangeEnd >= page.total}
                  onClick={() => setOffset(offset + pageSize)}
                  className="inline-flex h-7 items-center gap-0.5 rounded px-1.5 transition-colors hover:bg-subtle hover:text-ink disabled:pointer-events-none disabled:opacity-40"
                >
                  下一页
                  <ChevronRight className="size-3.5" />
                </button>
              </div>
              <Select
                aria-label="每页显示条数"
                value={pageSize}
                onChange={(event) => changePageSize(Number(event.target.value) as PageSize)}
                className="w-[96px]"
              >
                {PAGE_SIZES.map((size) => (
                  <option key={size} value={size}>
                    {size} 条/页
                  </option>
                ))}
              </Select>
            </div>
          </div>
        )}
      </div>

      <ConfirmDialog
        open={!!deleteTarget}
        busy={busy}
        spec={
          deleteTarget
            ? {
                title: "删除通知",
                target: deleteTarget.title,
                impact: [
                  "仅从当前管理员的通知中心隐藏这条已处理通知",
                  "不会删除原始申请、告警或任务数据，也不影响其他管理员",
                ],
                confirmLabel: "删除通知",
                danger: true,
              }
            : null
        }
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void doDelete()}
      />
      <ConfirmDialog
        open={clearOpen}
        busy={busy}
        spec={{
          title: "清理已处理通知",
          target: "当前管理员的全部已处理通知",
          impact: [
            "批量隐藏当前管理员通知中心里所有已处理的历史通知",
            "待处理通知不会删除；原始业务数据和其他管理员不受影响",
          ],
          confirmLabel: "清理已处理",
          danger: true,
        }}
        onCancel={() => setClearOpen(false)}
        onConfirm={() => void doClear()}
      />
    </>
  );
}
