import { useMemo, useState } from "react";
import { BadgeCheck, Bell, Inbox, ListChecks, MonitorSmartphone, RefreshCw } from "lucide-react";
import { PageHeader, Button, Tabs } from "../../ds/primitives";
import { EmptyState, ErrorState } from "../../ds/feedback";
import { Tag } from "../../ds/status";
import { useNotifications } from "../state/notifications";
import { notificationKind, notificationTarget, type NotificationKind } from "../state/notification-target";
import { useRouter } from "../../lib/router";
import { useOps } from "../../state/ops";
import { fmtDateTime, fmtRelative } from "../../lib/format";
import { cx } from "../../ds/cx";
import type { ApiNotification } from "../../api/types";

const kindMeta: Record<NotificationKind, { label: string; icon: typeof Bell; tone: "brand" | "warn" | "bad" }> = {
  certificate_request: { label: "签发申请", icon: MonitorSmartphone, tone: "brand" },
  user_verification: { label: "认证申请", icon: BadgeCheck, tone: "brand" },
  alert: { label: "告警", icon: Bell, tone: "warn" },
  operation: { label: "任务", icon: ListChecks, tone: "bad" },
};

export default function Notifications() {
  const { navigate } = useRouter();
  const { openOp } = useOps();
  const { items, unreadCount, loading, error, refresh, markRead, markAllRead } = useNotifications();
  const [filter, setFilter] = useState<"all" | NotificationKind>("all");

  const counts = useMemo(() => {
    const result = { all: items.length, certificate_request: 0, user_verification: 0, alert: 0, operation: 0 } as Record<"all" | NotificationKind, number>;
    for (const item of items) result[notificationKind(item.type)] += 1;
    return result;
  }, [items]);

  const list = useMemo(
    () => (filter === "all" ? items : items.filter((item) => notificationKind(item.type) === filter)),
    [items, filter],
  );

  const open = async (item: ApiNotification) => {
    if (!item.read_at) await markRead(item.key);
    if (notificationKind(item.type) === "operation") {
      openOp(item.key.split(":")[1] ?? "");
      return;
    }
    const target = notificationTarget(item);
    if (target) navigate(target);
  };

  return (
    <>
      <PageHeader
        title="通知中心"
        desc="待审批签发申请、认证申请、未处理告警与需关注任务的聚合通知 · 点击通知前往对应业务页面"
        meta={
          <div className="flex items-center gap-2">
            <Tag tone={unreadCount > 0 ? "bad" : "neutral"}>
              {unreadCount > 0 ? unreadCount + " 条未读" : "全部已读"}
            </Tag>
            <Button size="sm" icon={<RefreshCw className="size-3.5" />} onClick={() => void refresh()}>
              刷新
            </Button>
            {unreadCount > 0 && (
              <Button size="sm" onClick={() => void markAllRead()}>
                全部已读
              </Button>
            )}
          </div>
        }
      />
      <Tabs
        className="mb-4"
        value={filter}
        onChange={setFilter}
        tabs={[
          { key: "all", label: "全部", count: counts.all },
          { key: "certificate_request", label: "签发申请", count: counts.certificate_request },
          { key: "user_verification", label: "认证申请", count: counts.user_verification },
          { key: "alert", label: "告警", count: counts.alert },
          { key: "operation", label: "任务", count: counts.operation },
        ]}
      />
      {error && (
        <ErrorState
          title="通知读取失败"
          desc={error}
          compact
          onRetry={() => void refresh()}
        />
      )}
      {!error && loading && list.length === 0 ? (
        <div className="py-14 text-center text-sm text-ink-3">加载中…</div>
      ) : !error && list.length === 0 ? (
        <EmptyState
          icon={<Inbox className="size-5" />}
          title="暂无通知"
          desc="当前筛选条件下没有通知记录"
        />
      ) : (
        <div className="overflow-hidden rounded-lg border border-line bg-surface">
          <ul className="divide-y divide-line">
            {list.map((item) => {
              const kind = notificationKind(item.type);
              const meta = kindMeta[kind];
              const unread = !item.read_at;
              const Icon = meta.icon;
              return (
                <li key={item.key}>
                  <button
                    onClick={() => void open(item)}
                    className={cx(
                      "flex w-full items-start gap-3 px-4 py-3 text-left transition-colors hover:bg-subtle",
                      unread && "bg-brand-soft/40",
                    )}
                  >
                    <span
                      className={cx(
                        "mt-1 grid size-8 shrink-0 place-items-center rounded-lg",
                        unread ? "bg-brand-soft text-brand" : "bg-unk-soft text-ink-3",
                      )}
                    >
                      <Icon className="size-4" />
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="flex flex-wrap items-center gap-2">
                        <span className={cx("text-sm", unread ? "font-medium text-ink" : "text-ink-2")}>
                          {item.title}
                        </span>
                        <Tag tone={meta.tone} noIcon>
                          {meta.label}
                        </Tag>
                        {unread && <span className="size-2 rounded-full bg-bad" aria-label="未读" />}
                      </span>
                      <span className="mt-0.5 block truncate text-xs text-ink-2">{item.summary}</span>
                      <span className="mt-1 block text-[11px] text-ink-3">
                        {fmtDateTime(item.created_at, true)} · {fmtRelative(item.created_at)}
                        {item.read_at ? " · 已读" : ""}
                      </span>
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
        </div>
      )}
    </>
  );
}