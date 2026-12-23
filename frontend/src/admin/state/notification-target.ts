import type { ApiNotification } from "../../api/types"

export type NotificationKind = "certificate_request" | "user_verification" | "alert" | "operation"

export const notificationKindLabels: Record<NotificationKind, string> = {
  certificate_request: "签发申请",
  user_verification: "认证申请",
  alert: "告警",
  operation: "任务",
}

export function notificationKind(value: string): NotificationKind {
  return value === "certificate_request" || value === "user_verification" || value === "alert" || value === "operation" ? value : "alert"
}

/** The business page a notification should open. Operations use the task
 *  drawer (opened via openOp) instead of a URL, so they return null. */
export function notificationTarget(notification: ApiNotification): string | null {
  switch (notificationKind(notification.type)) {
    case "certificate_request":
      return "/admin/certificates?request=" + encodeURIComponent(notification.key.split(":")[1] ?? "")
    case "user_verification":
      return "/admin/users?tab=verifications&request=" + encodeURIComponent(notification.key.split(":")[1] ?? "")
    case "alert":
      return "/admin/alerts?id=" + encodeURIComponent(notification.key.split(":")[1] ?? "")
    case "operation":
      return null
  }
}