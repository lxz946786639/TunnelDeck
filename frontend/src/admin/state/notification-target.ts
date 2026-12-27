import type { ApiNotification } from "../../api/types";
import type { Tone } from "../../ds/status";

export type NotificationKind = "certificate_request" | "user_verification" | "alert" | "operation";

export const notificationKindLabels: Record<NotificationKind, string> = {
  certificate_request: "签发申请",
  user_verification: "认证申请",
  alert: "告警",
  operation: "任务",
};

export function notificationKind(value: string): NotificationKind {
  return value === "certificate_request" ||
    value === "user_verification" ||
    value === "alert" ||
    value === "operation"
    ? value
    : "alert";
}

export function notificationStateMeta(item: ApiNotification): { label: string; tone: Tone } {
  switch (notificationKind(item.type)) {
    case "certificate_request":
      if (item.state === "pending") return { label: "待审批", tone: "warn" };
      if (item.state === "approved") return { label: "已通过", tone: "ok" };
      if (item.state === "rejected") return { label: "已拒绝", tone: "bad" };
      if (item.state === "failed") return { label: "签发失败", tone: "bad" };
      break;
    case "user_verification":
      if (item.state === "pending") return { label: "待审批", tone: "warn" };
      if (item.state === "approved") return { label: "已通过", tone: "ok" };
      if (item.state === "rejected") return { label: "已拒绝", tone: "bad" };
      break;
    case "alert":
      if (item.state === "open") return { label: "待确认", tone: "warn" };
      if (item.state === "acknowledged") return { label: "已确认", tone: "brand" };
      if (item.state === "processing") return { label: "处理中", tone: "brand" };
      if (item.state === "reopened") return { label: "重新打开", tone: "bad" };
      if (item.state === "resolved") return { label: "已解决", tone: "ok" };
      break;
    case "operation":
      if (item.state === "failed" || item.state === "manual_recovery_required")
        return { label: item.state === "failed" ? "执行失败" : "需人工恢复", tone: "bad" };
      if (item.state === "partially_failed") return { label: "部分失败", tone: "warn" };
      if (item.state === "rolled_back") return { label: "已回滚", tone: "warn" };
      if (item.state === "rollback_running") return { label: "回滚中", tone: "warn" };
      if (item.state === "succeeded") return { label: "已成功", tone: "ok" };
      if (item.state === "cancelled") return { label: "已取消", tone: "neutral" };
      if (item.state === "running") return { label: "执行中", tone: "brand" };
      if (item.state === "queued") return { label: "排队中", tone: "neutral" };
      break;
  }
  return item.status === "resolved"
    ? { label: "已处理", tone: "ok" }
    : { label: "待处理", tone: "warn" };
}

/** The business page a notification should open. Operations use the task
 *  drawer (opened via openRemoteOp) instead of a URL, so they return null. */
export function notificationTarget(notification: ApiNotification): string | null {
  const sourceID = notification.key.split(":")[1] ?? "";
  switch (notificationKind(notification.type)) {
    case "certificate_request":
      return "/admin/certificates?request=" + encodeURIComponent(sourceID);
    case "user_verification":
      return "/admin/users?tab=verifications&request=" + encodeURIComponent(sourceID);
    case "alert":
      return "/admin/alerts?id=" + encodeURIComponent(sourceID);
    case "operation":
      return null;
  }
}
