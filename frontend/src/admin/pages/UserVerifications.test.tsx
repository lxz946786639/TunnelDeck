import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import UserVerifications from "./UserVerifications";

const mocks = vi.hoisted(() => ({
  path: "/admin/users?tab=verifications",
  list: vi.fn(),
  review: vi.fn(),
  refreshInventory: vi.fn(),
}));

vi.mock("../../lib/router", () => ({
  useRouter: () => ({ path: mocks.path, navigate: vi.fn() }),
}));

vi.mock("../Inventory", () => ({
  useInventory: () => ({ refresh: mocks.refreshInventory }),
}));

vi.mock("../../api/admin", () => ({
  listVerificationRequests: mocks.list,
  reviewVerificationRequest: mocks.review,
}));

const pending = {
  id: "v-1",
  user_id: "u-1",
  username: "alice",
  display_name: "小明",
  source: "registration" as const,
  role: "user" as const,
  account_type: "temp" as const,
  account_state: "active",
  valid_until: "2026-12-30T00:00:00Z",
  real_name: "张三",
  state: "pending" as const,
  review_note: "",
  created_at: "2026-01-01T00:00:00Z",
};

beforeEach(() => {
  mocks.path = "/admin/users?tab=verifications";
  mocks.list.mockReset().mockResolvedValue({ items: [] });
  mocks.review.mockReset().mockResolvedValue({ ok: true });
  mocks.refreshInventory.mockReset().mockResolvedValue(undefined);
});

describe("UserVerifications filters and notification link", () => {
  it("queries with debounced username and real-name filters", async () => {
    render(<UserVerifications />);
    await waitFor(() =>
      expect(mocks.list).toHaveBeenCalledWith(
        { state: "pending", username: "", real_name: "" },
        expect.any(AbortSignal),
      ),
    );
    fireEvent.change(screen.getByPlaceholderText("用户名"), { target: { value: "alice" } });
    fireEvent.change(screen.getByPlaceholderText("真实姓名"), { target: { value: "张三" } });
    await waitFor(
      () =>
        expect(mocks.list).toHaveBeenLastCalledWith(
          { state: "pending", username: "alice", real_name: "张三" },
          expect.any(AbortSignal),
        ),
      { timeout: 1500 },
    );
  });

  it("opens the linked pending request, requires a decision, and refreshes inventory after approval", async () => {
    mocks.path = "/admin/users?tab=verifications&request=v-1";
    mocks.list.mockResolvedValue({ items: [pending] });
    render(<UserVerifications />);
    const dialog = await screen.findByRole("dialog", { name: "实名认证审批" });
    expect(within(dialog).getByRole("button", { name: "请选择审批决定" })).toBeDisabled();
    expect(within(dialog).getByText("小明")).toBeInTheDocument();
    expect(within(dialog).getByText("注册")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("radio", { name: "通过" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "确认通过" }));
    await waitFor(() => expect(mocks.review).toHaveBeenCalledWith("v-1", "approve", ""));
    await waitFor(() => expect(mocks.refreshInventory).toHaveBeenCalled());
    expect(dialog).not.toBeInTheDocument();
  });

  it("requires a review note when rejecting", async () => {
    mocks.list.mockResolvedValue({ items: [pending] });
    render(<UserVerifications />);
    fireEvent.click(await screen.findByRole("button", { name: "审批" }));
    const dialog = await screen.findByRole("dialog", { name: "实名认证审批" });
    fireEvent.click(within(dialog).getByRole("radio", { name: "拒绝" }));
    expect(within(dialog).getByRole("button", { name: "确认拒绝" })).toBeDisabled();
    expect(within(dialog).getByText("拒绝认证申请时必须填写审批意见")).toBeInTheDocument();
    const noteInput = within(dialog).getByPlaceholderText(/请说明拒绝原因/);
    fireEvent.change(noteInput, { target: { value: "真实姓名与资料不一致" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "确认拒绝" }));
    await waitFor(() =>
      expect(mocks.review).toHaveBeenCalledWith("v-1", "reject", "真实姓名与资料不一致"),
    );
  });

  it("shows review notes and processed state for handled requests", async () => {
    mocks.list.mockResolvedValue({
      items: [
        {
          ...pending,
          id: "v-2",
          state: "rejected",
          reviewed_at: "2026-01-02T00:00:00Z",
          review_note: "姓名与资料不一致",
        },
      ],
    });
    render(<UserVerifications />);
    expect(await screen.findByText("姓名与资料不一致")).toBeInTheDocument();
    expect(screen.getByText("已处理")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "审批" })).not.toBeInTheDocument();
  });
});
