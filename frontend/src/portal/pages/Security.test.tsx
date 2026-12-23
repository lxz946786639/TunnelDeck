import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Security from "./Security";

const mocks = vi.hoisted(() => ({
  updateDisplayName: vi.fn(),
  logout: vi.fn(),
}));

vi.mock("../../state/session", () => ({
  useSession: () => ({
    session: {
      userId: "u-1",
      login: "zhang.san",
      displayName: "张三",
      role: "user",
      accountType: "long",
      mustChangePassword: false,
      startedAt: "2026-01-01T00:00:00Z",
    },
    logout: mocks.logout,
    updateDisplayName: mocks.updateDisplayName,
  }),
}));

vi.mock("../../api/admin", () => ({
  getSystemSettings: vi.fn(() => Promise.resolve({ settings: null })),
}));

beforeEach(() => {
  mocks.updateDisplayName.mockReset().mockResolvedValue(undefined);
  mocks.logout.mockReset();
});

describe("Security profile card", () => {
  it("lets the user edit their display name and saves it", async () => {
    render(<Security />);
    const input = screen.getByDisplayValue("张三");
    expect(input).toBeInTheDocument();
    fireEvent.change(input, { target: { value: "李四" } });
    fireEvent.click(screen.getByRole("button", { name: "保存姓名" }));
    await waitFor(() => expect(mocks.updateDisplayName).toHaveBeenCalledWith("李四"));
  });

  it("shows a confirmation after saving", async () => {
    render(<Security />);
    const input = screen.getByDisplayValue("张三");
    fireEvent.change(input, { target: { value: "李四" } });
    fireEvent.click(screen.getByRole("button", { name: "保存姓名" }));
    expect(await screen.findByText("姓名已更新，页面顶部与菜单会同步显示新姓名。")).toBeInTheDocument();
  });
});
