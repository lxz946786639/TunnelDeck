import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ToastProvider } from "../../ds/overlay";
import { NotificationsProvider, useNotifications } from "./notifications";

const notification = {
  id: "notification-1",
  key: "alert:a-1",
  type: "alert",
  title: "证书即将到期",
  summary: "证书将在 7 天内到期",
  severity: "warning",
  state: "open",
  status: "active",
  created_at: "2026-01-01T00:00:00Z",
  activity_at: "2026-01-01T00:00:00Z",
};

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function Probe() {
  const value = useNotifications();
  const item = value.items[0];
  return (
    <div>
      <span data-testid="unread">{value.unreadCount}</span>
      <span data-testid="read-state">{item?.read_at ? "read" : "unread"}</span>
      <button onClick={() => void value.markRead(notification.id)}>标记已读</button>
    </div>
  );
}

describe("NotificationsProvider", () => {
  beforeEach(() => {
    vi.stubGlobal(
      "fetch",
      vi
        .fn()
        .mockResolvedValueOnce(jsonResponse({ items: [notification], unread_count: 1 }))
        .mockResolvedValueOnce(
          jsonResponse(
            { error: { code: "WRITE_FAILED", message: "保存失败", request_id: "req-read-1" } },
            500,
          ),
        ),
    );
  });

  it("rolls back an optimistic read and surfaces the request id", async () => {
    render(
      <ToastProvider>
        <NotificationsProvider>
          <Probe />
        </NotificationsProvider>
      </ToastProvider>,
    );
    await waitFor(() => expect(screen.getByTestId("unread")).toHaveTextContent("1"));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "标记已读" }));
    });
    await waitFor(() => expect(screen.getByTestId("read-state")).toHaveTextContent("unread"));
    expect(screen.getByTestId("unread")).toHaveTextContent("1");
    expect(await screen.findByText("标记已读失败")).toBeInTheDocument();
    expect(screen.getByText(/req-read-1/)).toBeInTheDocument();
  });
  it("applies SSE snapshots directly and only refreshes business data when non-read fields change", async () => {
    let source: FakeEventSource | null = null;
    class FakeEventSource {
      private listeners = new Map<string, ((event: MessageEvent) => void)[]>();
      readyState = 1;
      constructor() {
        source = this;
      }
      addEventListener(name: string, handler: (event: MessageEvent) => void) {
        this.listeners.set(name, [...(this.listeners.get(name) ?? []), handler]);
      }
      emit(name: string, payload: unknown) {
        for (const handler of this.listeners.get(name) ?? []) {
          handler(new MessageEvent(name, { data: JSON.stringify(payload) }));
        }
      }
      close() {
        this.readyState = 2;
      }
    }
    vi.stubGlobal("EventSource", FakeEventSource);
    const fetchMock = vi.fn(async () => jsonResponse({ items: [], unread_count: 0 }));
    vi.stubGlobal("fetch", fetchMock);
    const onChanged = vi.fn();
    render(
      <ToastProvider>
        <NotificationsProvider onChanged={onChanged}>
          <Probe />
        </NotificationsProvider>
      </ToastProvider>,
    );
    await waitFor(() => expect(source).not.toBeNull());
    await act(async () => {
      source!.emit("notifications", { items: [notification], unread_count: 1 });
    });
    expect(screen.getByTestId("read-state")).toHaveTextContent("unread");
    expect(onChanged).toHaveBeenCalledOnce();

    await act(async () => {
      source!.emit("notifications", {
        items: [{ ...notification, read_at: "2026-01-01T00:01:00Z" }],
        unread_count: 0,
      });
    });
    expect(screen.getByTestId("read-state")).toHaveTextContent("read");
    expect(screen.getByTestId("unread")).toHaveTextContent("0");
    expect(onChanged).toHaveBeenCalledOnce();
    expect(fetchMock).toHaveBeenCalledOnce();
  });
});
