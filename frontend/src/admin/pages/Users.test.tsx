import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Users from "./Users";
import { RouterProvider } from "../../lib/router";

const mocks = vi.hoisted(() => ({
  users: [] as Array<Record<string, unknown>>,
  certificates: [] as Array<Record<string, unknown>>,
  refresh: vi.fn(),
  openOp: vi.fn(),
  upsertOperation: vi.fn(),
  setCenterOpen: vi.fn(),
  disableUser: vi.fn(),
  updateUser: vi.fn(),
  deleteUser: vi.fn(),
  renewUser: vi.fn(),
  listVerificationRequests: vi.fn(),
  reviewVerificationRequest: vi.fn(),
}));

vi.mock("../../api/admin", () => ({
  createUser: vi.fn(),
  deleteUser: mocks.deleteUser,
  disableUser: mocks.disableUser,
  updateUser: mocks.updateUser,
  renewUser: mocks.renewUser,
  restoreUser: vi.fn(),
  resetUserPassword: vi.fn(),
  getSystemSettings: vi.fn(() => Promise.resolve({ settings: null })),
  listUsers: vi.fn(),
  listCertificateAssets: vi.fn(),
  listVerificationRequests: mocks.listVerificationRequests,
  reviewVerificationRequest: mocks.reviewVerificationRequest,
}));

vi.mock("../Inventory", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../Inventory")>();
  return {
    ...actual,
    useInventory: () => ({
      users: mocks.users,
      certificates: mocks.certificates,
      refresh: mocks.refresh,
    }),
    Filter: () => null,
    Status: () => null,
  };
});

vi.mock("../../state/ops", () => ({
  useOps: () => ({
    openOp: mocks.openOp,
    upsertOperation: mocks.upsertOperation,
    setCenterOpen: mocks.setCenterOpen,
  }),
}));

vi.mock("../../state/systemSettings", () => ({
  useSystemSettings: () => ({
    default_account_type: "long",
    temp_account_default_days: 7,
    certificate_limit_per_user: 7,
    temp_cert_limit_per_user: 2,
    password_min_length: 6,
  }),
}));

const admin = {
  id: "u-admin",
  login: "admin",
  displayName: "管理员",
  role: "admin",
  source: "manual",
  accountType: "long",
  status: "active",
  createdAt: "2026-01-01T00:00:00Z",
  note: "",
  deletePending: false,
};
const normal = {
  id: "u-user",
  login: "zhang.san",
  displayName: "张三",
  role: "user",
  source: "registration",
  accountType: "long",
  status: "active",
  createdAt: "2026-01-01T00:00:00Z",
  note: "备注甲",
  deletePending: false,
};

beforeEach(() => {
  window.history.replaceState(null, "", window.location.pathname);
  mocks.users = [admin, normal];
  mocks.certificates = [];
  mocks.refresh.mockReset().mockResolvedValue(undefined);
  mocks.openOp.mockReset();
  mocks.upsertOperation.mockReset();
  mocks.setCenterOpen.mockReset();
  mocks.disableUser
    .mockReset()
    .mockResolvedValue({ ok: true, state: "disabled", operation_id: "op-1" });
  mocks.updateUser.mockReset().mockResolvedValue({ user: {} });
  mocks.renewUser.mockReset().mockResolvedValue({ ok: true, user: {} });
  mocks.listVerificationRequests.mockReset().mockResolvedValue({ items: [] });
  mocks.reviewVerificationRequest.mockReset().mockResolvedValue({ ok: true });
  window.location.hash = "";
});

describe("Users admin protection", () => {
  it("shows normal and temporary certificate quotas separately", async () => {
    mocks.certificates = [
      { userId: "u-user", certStatus: "valid", certificateType: "normal" },
      { userId: "u-user", certStatus: "expiring", certificateType: "normal" },
      { userId: "u-user", certStatus: "valid", certificateType: "temp" },
      { userId: "u-user", certStatus: "revoked", certificateType: "temp" },
    ];
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );

    const row = screen.getByRole("row", { name: /zhang\.san/ });
    expect(within(row).getByText("普通 2/7")).toBeInTheDocument();
    expect(within(row).getByText("临时 1/2")).toBeInTheDocument();
    expect(within(row).queryByText("3/7")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("row", { name: /zhang\.san/ }));
    await screen.findByText("账号详情 · zhang.san");
    expect(screen.getAllByText(/2\/7/)).toHaveLength(2);
    expect(screen.getAllByText(/1\/2/)).toHaveLength(2);
  });

  it("shows account source labels in the list and details", async () => {
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );
    const adminRow = screen.getByRole("row", { name: /admin/ });
    const normalRow = screen.getByRole("row", { name: /zhang\.san/ });
    expect(within(adminRow).getByText("系统")).toBeInTheDocument();
    expect(within(normalRow).getByText("注册")).toBeInTheDocument();
    fireEvent.click(normalRow);
    await screen.findByText("账号详情 · zhang.san");
    const drawer = screen.getByRole("dialog");
    expect(within(drawer).getByText("注册")).toBeInTheDocument();
  });

  it("hides disable and delete actions for admin accounts", () => {
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );
    const adminRow = screen.getByText("admin").closest("tr")!;
    const adminButtons = Array.from(adminRow.querySelectorAll("button")).map(
      (b) => b.textContent ?? "",
    );
    expect(adminButtons.some((t) => t.includes("停用"))).toBe(false);
    expect(adminButtons.some((t) => t.includes("删除"))).toBe(false);
    expect(screen.getByRole("button", { name: "停用" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "删除" })).toBeInTheDocument();
  });

  it("saves edited profile via updateUser with only name and note", async () => {
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("row", { name: /zhang\.san/ }));
    await screen.findByText("账号详情 · zhang.san");
    fireEvent.click(screen.getByRole("button", { name: "编辑资料" }));
    const nameInput = await screen.findByDisplayValue("张三");
    fireEvent.change(nameInput, { target: { value: "李四" } });
    const noteInput = screen.getByDisplayValue("备注甲");
    fireEvent.change(noteInput, { target: { value: "备注乙" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() =>
      expect(mocks.updateUser).toHaveBeenCalledWith("u-user", {
        display_name: "李四",
        note: "备注乙",
      }),
    );
  });

  it("opens the task center with the disable operation after disabling", async () => {
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "停用" }));
    const dialog = await screen.findByRole("dialog");
    const ack = dialog.querySelector('input[type="checkbox"]');
    expect(ack).not.toBeNull();
    fireEvent.click(ack!);
    fireEvent.click(within(dialog).getByRole("button", { name: "确认停用" }));
    await waitFor(() => expect(mocks.disableUser).toHaveBeenCalledWith("u-user"));
    await waitFor(() =>
      expect(mocks.upsertOperation).toHaveBeenCalledWith(
        expect.objectContaining({ id: "op-1", title: "停用账号", category: "账号" }),
      ),
    );
    expect(mocks.openOp).toHaveBeenCalledWith("op-1");
    expect(mocks.setCenterOpen).toHaveBeenCalledWith(true);
  });
  it("renews an active temporary account by accumulated days and refreshes inventory", async () => {
    const temporary = {
      ...normal,
      accountType: "temp",
      status: "active",
      expiresAt: new Date(Date.now() + 2 * 86400000).toISOString(),
    };
    mocks.users = [admin, temporary];
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );
    const row = screen.getByRole("row", { name: /zhang\.san/ });
    fireEvent.click(within(row).getByRole("button", { name: "续期" }));
    const dialog = await screen.findByRole("dialog", { name: "临时账号续期 · zhang.san" });
    const daysInput = within(dialog).getByDisplayValue("7");
    fireEvent.change(daysInput, { target: { value: "10" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "确认续期" }));
    await waitFor(() => expect(mocks.renewUser).toHaveBeenCalledWith("u-user", 10));
    await waitFor(() => expect(mocks.refresh).toHaveBeenCalled());
  });

  it("opens the linked account detail from a user query", async () => {
    window.location.hash = "#/admin/users?user=u-user";
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );
    expect(await screen.findByText("账号详情 · zhang.san")).toBeInTheDocument();
  });
  it("renders account and verification tabs with counts and keeps header actions", async () => {
    mocks.listVerificationRequests.mockResolvedValue({
      items: [
        { id: "v-1", state: "pending" },
        { id: "v-2", state: "pending" },
      ],
    });
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );
    const accountsTab = screen.getByRole("tab", { name: /账号列表/ });
    const verificationTab = screen.getByRole("tab", { name: /认证申请/ });
    expect(accountsTab).toHaveAttribute("aria-selected", "true");
    expect(accountsTab).toHaveTextContent("2");
    await waitFor(() => expect(verificationTab).toHaveTextContent("2"));
    expect(screen.getByRole("button", { name: "刷新" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "CSV 导入" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "新建账号" })).toBeInTheDocument();
  });

  it("opens the operations recycle bin from the header shortcut", () => {
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: "回收站" }));
    expect(window.location.hash).toBe("#/admin/ops?tab=trash");
  });

  it("switches to the verification tab via URL and refreshes only the active tab", async () => {
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() => expect(mocks.refresh).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole("tab", { name: /认证申请/ }));
    await waitFor(() => expect(window.location.hash).toBe("#/admin/users?tab=verifications"));
    expect(await screen.findByPlaceholderText("用户名")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "CSV 导入" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "新建账号" })).toBeInTheDocument();
    const before = mocks.listVerificationRequests.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: "刷新" }));
    await waitFor(() =>
      expect(mocks.listVerificationRequests.mock.calls.length).toBeGreaterThan(before),
    );
    expect(mocks.refresh).toHaveBeenCalledTimes(1);
  });

  it("auto-opens a linked verification request from the merged route", async () => {
    mocks.listVerificationRequests.mockResolvedValue({
      items: [
        {
          id: "v-1",
          user_id: "u-1",
          username: "alice",
          real_name: "张三",
          state: "pending",
          created_at: "2026-01-01T00:00:00Z",
        },
      ],
    });
    window.location.hash = "#/admin/users?tab=verifications&request=v-1";
    render(
      <RouterProvider>
        <Users />
      </RouterProvider>,
    );
    expect(await screen.findByRole("dialog", { name: "实名认证审批" })).toBeInTheDocument();
  });
});
