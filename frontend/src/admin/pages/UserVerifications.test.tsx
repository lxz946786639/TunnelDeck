import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import UserVerifications from "./UserVerifications";

const mocks = vi.hoisted(() => ({
  path: "/admin/user-verifications",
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

beforeEach(() => {
  mocks.path = "/admin/user-verifications";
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

  it("opens the linked pending request and refreshes inventory after approval", async () => {
    mocks.path = "/admin/user-verifications?request=v-1";
    mocks.list.mockResolvedValue({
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
    render(<UserVerifications />);
    const dialog = await screen.findByRole("dialog", { name: "通过实名认证" });
    fireEvent.click(screen.getByRole("button", { name: "确认通过" }));
    await waitFor(() => expect(mocks.review).toHaveBeenCalledWith("v-1", "approve"));
    await waitFor(() => expect(mocks.refreshInventory).toHaveBeenCalled());
    expect(dialog).not.toBeInTheDocument();
  });
});
