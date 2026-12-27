import { describe, expect, it } from "vitest";
import {
  notificationKind,
  notificationKindLabels,
  notificationTarget,
} from "./notification-target";

describe("notification target mapping", () => {
  it("maps pending verification notifications to the review page", () => {
    expect(notificationKind("user_verification")).toBe("user_verification");
    expect(notificationKindLabels.user_verification).toBe("认证申请");
    expect(
      notificationTarget({
        id: "notification-1",
        key: "user_verification:v-1",
        type: "user_verification",
        title: "实名认证申请 · alice",
        summary: "申请真实姓名：张三，等待审批",
        severity: "brand",
        state: "pending",
        status: "active",
        activity_at: "2026-01-01T00:00:00Z",
        created_at: "2026-01-01T00:00:00Z",
      }),
    ).toBe("/admin/users?tab=verifications&request=v-1");
  });
});
