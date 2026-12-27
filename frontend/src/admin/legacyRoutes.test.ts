import { describe, expect, it } from "vitest";
import { adminNav } from "./nav";
import { legacyAdminRedirect } from "./legacyRoutes";

describe("merged user verification navigation", () => {
  it("removes the standalone verification menu", () => {
    expect(adminNav.some((item) => item.path === "/admin/user-verifications")).toBe(false);
    // 认证申请已并入用户管理页的 Tab，导航只保留 /admin/users 入口。
    expect(adminNav.some((item) => item.path === "/admin/users")).toBe(true);
  });

  it("redirects the legacy route and preserves request links", () => {
    expect(legacyAdminRedirect("/admin/user-verifications")).toBe("/admin/users?tab=verifications");
    expect(legacyAdminRedirect("/admin/user-verifications?request=v-1")).toBe(
      "/admin/users?tab=verifications&request=v-1",
    );
    expect(legacyAdminRedirect("/admin/users")).toBeNull();
  });

  it("removes the standalone trash navigation without a legacy redirect", () => {
    expect(adminNav.some((item) => item.path === "/admin/trash")).toBe(false);
    expect(legacyAdminRedirect("/admin/trash")).toBeNull();
  });
});
