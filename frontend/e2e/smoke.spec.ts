import { expect, test, type Page, type Route } from "@playwright/test";

const admin = {
  id: "u-admin",
  username: "admin",
  display_name: "系统管理员",
  role: "admin",
  account_type: "long",
  state: "active",
  must_change_password: false,
  created_at: "2026-01-01T00:00:00Z",
  note: "",
};

async function configureApi(
  page: Page,
  user = admin,
  options: { configured?: boolean; saved?: boolean } = {},
) {
  let configured = options.configured ?? false;
  const calls: string[] = [];
  await page.route("**/api/v1/**", async (route: Route) => {
    const request = route.request();
    const url = new URL(request.url());
    calls.push(`${request.method()} ${url.pathname}`);
    if (url.pathname === "/api/v1/me") {
      return route.fulfill({ json: { user, csrf_token: "csrf-test" } });
    }
    if (url.pathname === "/api/v1/notifications/stream") {
      return route.fulfill({ status: 204 });
    }
    if (url.pathname === "/api/v1/client-endpoint") {
      if (request.method() === "PUT") {
        const input = request.postDataJSON() as { remote_host: string; remote_port: number };
        configured = true;
        return route.fulfill({
          json: {
            ok: true,
            configured,
            endpoint: { ...input, updated_at: "2026-01-01T00:00:00Z" },
          },
        });
      }
      return route.fulfill({
        json: configured
          ? {
              configured: true,
              endpoint: {
                remote_host: "vpn.example.com",
                remote_port: 1194,
                updated_at: "2026-01-01T00:00:00Z",
              },
            }
          : { configured: false, endpoint: null },
      });
    }
    if (url.pathname === "/api/v1/network/defaults") {
      return route.fulfill({ json: { defaults: {} } });
    }
    if (url.pathname === "/api/v1/notifications") {
      return route.fulfill({ json: { items: [], unread_count: 0 } });
    }
    return route.fulfill({ json: { items: [], next_cursor: null, ok: true } });
  });
  return calls;
}

test("first-time client endpoint setup works on desktop and mobile", async ({ page, isMobile }) => {
  await configureApi(page);
  await page.goto("/#/admin/client-endpoint");
  await expect(page.getByRole("heading", { name: "客户端接入" })).toBeVisible();
  await expect(page.getByText("尚未配置客户端接入地址")).toBeVisible();
  await expect(page.getByPlaceholder(/172\.16\.30\.227/)).toHaveCount(0);

  await page.getByLabel("服务器地址").fill("vpn.example.com");
  await page.getByLabel("端口").fill("1194");
  await page.getByRole("button", { name: "保存" }).click();
  await expect(page.getByText("客户端接入地址已保存")).toBeVisible();
  await expect(page.getByText(/当前生效：vpn\.example\.com:1194/)).toBeVisible();

  if (isMobile) {
    await page.getByRole("button", { name: "展开导航" }).click();
    await expect(page.getByRole("navigation", { name: "管理导航" })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("navigation", { name: "管理导航" })).toBeHidden();
  }
});

test("normal users receive the forbidden page without mounting admin data", async ({ page }) => {
  const user = { ...admin, id: "u-user", username: "user", display_name: "普通用户", role: "user" };
  const calls = await configureApi(page, user);
  await page.goto("/#/admin/users");
  await expect(page.getByText("权限不足")).toBeVisible();
  await expect(page.getByRole("button", { name: "返回我的 VPN" })).toBeVisible();
  await expect.poll(() => calls.includes("GET /api/v1/users")).toBe(false);
});
