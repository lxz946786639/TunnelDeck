import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../ds/overlay";
import Notifications from "./Notifications";
import type { ApiNotification, ApiNotificationPage } from "../../api/types";

const mocks = vi.hoisted(() => ({
  list: vi.fn(),
  refresh: vi.fn(),
  markRead: vi.fn(),
  markAllRead: vi.fn(),
  remove: vi.fn(),
  clearResolved: vi.fn(),
  navigate: vi.fn(),
  openRemoteOp: vi.fn(),
  values: { unreadCount: 2, version: 0 },
}));

vi.mock("../../api/admin", () => ({ listNotifications: mocks.list }));
vi.mock("../../lib/router", () => ({ useRouter: () => ({ navigate: mocks.navigate }) }));
vi.mock("../../state/ops", () => ({ useOps: () => ({ openRemoteOp: mocks.openRemoteOp }) }));
vi.mock("../state/notifications", () => ({
  useNotifications: () => ({
    unreadCount: mocks.values.unreadCount,
    version: mocks.values.version,
    refresh: mocks.refresh,
    markRead: mocks.markRead,
    markAllRead: mocks.markAllRead,
    remove: mocks.remove,
    clearResolved: mocks.clearResolved,
  }),
}));

const counts = { all: 1, certificate_request: 1, user_verification: 0, alert: 0, operation: 0 };

function notification(overrides: Partial<ApiNotification> = {}): ApiNotification {
  return {
    id: "n-1",
    key: "certificate_request:req-1",
    type: "certificate_request",
    title: "签发申请 · alice",
    summary: "新证书申请（测试证书） · 等待审批",
    severity: "brand",
    state: "pending",
    status: "active",
    created_at: "2026-12-20T08:00:00Z",
    activity_at: "2026-12-20T08:00:00Z",
    ...overrides,
  };
}

function page(overrides: Partial<ApiNotificationPage> = {}): ApiNotificationPage {
  return { items: [], unread_count: 2, total: 0, counts, ...overrides };
}

function renderPage() {
  return render(
    <ToastProvider>
      <Notifications />
    </ToastProvider>,
  );
}

beforeEach(() => {
  for (const mock of [
    mocks.list,
    mocks.refresh,
    mocks.markRead,
    mocks.markAllRead,
    mocks.remove,
    mocks.clearResolved,
    mocks.navigate,
    mocks.openRemoteOp,
  ]) {
    mock.mockReset();
  }
  mocks.values.unreadCount = 2;
  mocks.values.version = 0;
  mocks.list.mockResolvedValue(page({ items: [notification()], total: 1 }));
  mocks.markRead.mockResolvedValue(undefined);
  mocks.markAllRead.mockResolvedValue(undefined);
  mocks.remove.mockResolvedValue(undefined);
  mocks.clearResolved.mockResolvedValue(undefined);
  mocks.openRemoteOp.mockResolvedValue(true);
});

describe("Notifications layout and interactions", () => {
  it("uses one category tab row and sends status, type and page-size filters", async () => {
    renderPage();
    await screen.findByText("签发申请 · alice");

    expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual([
      "全部1",
      "签发申请1",
      "认证申请0",
      "告警0",
      "任务0",
    ]);
    expect(screen.queryByRole("tab", { name: "待处理" })).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("通知状态"), { target: { value: "active" } });
    await waitFor(() =>
      expect(mocks.list).toHaveBeenLastCalledWith(
        expect.objectContaining({ type: "all", status: "active", limit: 20, offset: 0 }),
        expect.any(AbortSignal),
      ),
    );

    fireEvent.click(screen.getByRole("tab", { name: /告警/ }));
    await waitFor(() =>
      expect(mocks.list).toHaveBeenLastCalledWith(
        expect.objectContaining({ type: "alert", status: "active", limit: 20, offset: 0 }),
        expect.any(AbortSignal),
      ),
    );

    fireEvent.change(screen.getByLabelText("每页显示条数"), { target: { value: "50" } });
    await waitFor(() =>
      expect(mocks.list).toHaveBeenLastCalledWith(
        expect.objectContaining({ type: "alert", status: "active", limit: 50, offset: 0 }),
        expect.any(AbortSignal),
      ),
    );
  });

  it("opens rows, marks read, opens task drawer and confirms deletes", async () => {
    const operation = notification({
      id: "n-2",
      key: "operation:op-1",
      type: "operation",
      title: "任务需关注 · server_restart",
      summary: "任务已成功完成（目标：系统）",
      severity: "info",
      state: "succeeded",
      status: "resolved",
      activity_at: "2026-12-21T09:00:00Z",
      resolved_at: "2026-12-21T09:00:00Z",
      read_at: "2026-12-21T09:01:00Z",
    });
    mocks.list.mockResolvedValue(page({ items: [notification(), operation], total: 2 }));
    renderPage();
    await screen.findByText("签发申请 · alice");

    fireEvent.click(screen.getByRole("row", { name: /签发申请 · alice/ }));
    await waitFor(() => expect(mocks.markRead).toHaveBeenCalledWith("n-1"));
    expect(mocks.navigate).toHaveBeenCalledWith("/admin/certificates?request=req-1");

    fireEvent.click(screen.getByRole("row", { name: /任务需关注/ }));
    await waitFor(() => expect(mocks.openRemoteOp).toHaveBeenCalledWith("op-1"));

    fireEvent.click(screen.getByRole("button", { name: "全部已读" }));
    expect(mocks.markAllRead).toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "删除通知：任务需关注 · server_restart" }));
    const deleteDialog = await screen.findByRole("dialog", { name: "删除通知" });
    fireEvent.click(within(deleteDialog).getByRole("checkbox"));
    fireEvent.click(within(deleteDialog).getByRole("button", { name: "删除通知" }));
    await waitFor(() => expect(mocks.remove).toHaveBeenCalledWith("n-2"));

    fireEvent.click(screen.getByRole("button", { name: "清理已处理" }));
    const clearDialog = await screen.findByRole("dialog", { name: "清理已处理通知" });
    fireEvent.click(within(clearDialog).getByRole("checkbox"));
    fireEvent.click(within(clearDialog).getByRole("button", { name: "清理已处理" }));
    await waitFor(() => expect(mocks.clearResolved).toHaveBeenCalled());
  });

  it("returns to the first page when a page becomes empty and resets on page-size change", async () => {
    mocks.list.mockImplementation(async (query: { offset?: number }) => {
      if (query.offset === 20) return page({ items: [], total: 20 });
      return page({ items: [notification()], total: 21 });
    });
    renderPage();
    await screen.findByText("签发申请 · alice");

    fireEvent.click(screen.getByRole("button", { name: "2" }));
    await waitFor(() =>
      expect(mocks.list).toHaveBeenCalledWith(
        expect.objectContaining({ offset: 20 }),
        expect.any(AbortSignal),
      ),
    );
    await waitFor(() =>
      expect(mocks.list).toHaveBeenLastCalledWith(
        expect.objectContaining({ offset: 0, limit: 20 }),
        expect.any(AbortSignal),
      ),
    );

    fireEvent.change(screen.getByLabelText("每页显示条数"), { target: { value: "50" } });
    await waitFor(() =>
      expect(mocks.list).toHaveBeenLastCalledWith(
        expect.objectContaining({ offset: 0, limit: 50 }),
        expect.any(AbortSignal),
      ),
    );
  });

  it("renders the empty and error states inside the list card", async () => {
    mocks.list.mockResolvedValueOnce(page());
    const { unmount } = renderPage();
    expect(await screen.findByText("暂无通知")).toBeInTheDocument();
    unmount();

    mocks.list.mockRejectedValueOnce(new Error("network down"));
    renderPage();
    expect(await screen.findByText("通知读取失败")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });
});
