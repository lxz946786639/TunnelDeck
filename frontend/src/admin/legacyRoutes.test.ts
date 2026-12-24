import { describe, expect, it } from "vitest";
import { adminNav } from "./nav";
import { legacyAdminRedirect } from "./legacyRoutes";

describe("merged user verification navigation", () => {
  it("removes the standalone verification menu", () => {
    expect(adminNav.some((item) => item.path === "/admin/user-verifications")).toBe(false);
    expect(adminNav.find((item) => item.path === "/admin/users")?.scope.join(" ")).toContain("认证申请");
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
