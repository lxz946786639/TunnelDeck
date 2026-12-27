import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Connections from "./Connections";
import { RouterProvider } from "../../lib/router";
import type { ApiSession } from "../../api/types";

const mocks = vi.hoisted(() => ({
  listSessions: vi.fn(),
  listSessionHistory: vi.fn(),
  openOp: vi.fn(),
  upsertOperation: vi.fn(),
}));

vi.mock("../../api/admin", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../api/admin")>();
  return {
    ...actual,
    listSessions: mocks.listSessions,
    listSessionHistory: mocks.listSessionHistory,
    getSystemSettings: vi.fn(() =>
      Promise.resolve({
        settings: {
          default_account_type: "long",
          temp_account_default_days: 7,
          certificate_limit_per_user: 3,
          password_min_length: 6,
          cert_expiry_warn_days: [30, 14, 7, 1],
          account_expiry_warn_days: 3,
          session_idle_minutes: 30,
          session_absolute_minutes: 720,
          login_limit: 5,
          login_lock_minutes: 15,
          vpn_auth_fail_limit: 5,
          vpn_auth_lock_minutes: 15,
          audit_retention_days: 180,
          connection_retention_days: 90,
          backup_retention_days: 30,
          notification_retention_days: 30,
          registration_enabled: false,
          traffic_alert_enabled: false,
          traffic_alert_baseline_multiplier: 3,
          traffic_alert_min_rate_mbps: 10,
          traffic_alert_max_rate_mbps: 0,
          updated_at: "2026-01-01T00:00:00Z",
        },
      }),
    ),
  };
});

vi.mock("../Inventory", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../Inventory")>();
  return {
    ...actual,
    useInventory: () => ({
      users: [{ id: "u-1", login: "zhang.san" }],
      certificates: [
        { id: "cert-1", name: "设备一", userId: "u-1" },
        { id: "cert-2", name: "设备二", userId: "u-1" },
      ],
      stale: false,
      sample: "2026-01-01T00:00:00Z",
      refresh: vi.fn().mockResolvedValue(undefined),
    }),
    Filter: () => null,
  };
});

vi.mock("../../state/ops", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../state/ops")>();
  return {
    ...actual,
    useOps: () => ({
      openOp: mocks.openOp,
      upsertOperation: mocks.upsertOperation,
      setCenterOpen: vi.fn(),
    }),
    useRefreshOnOpsComplete: vi.fn(),
  };
});

const session = (id: string, certificateId: string): ApiSession => ({
  id,
  certificate_id: certificateId,
  server_epoch: "epoch-1",
  connection_id: "conn-" + id,
  common_name: "td-" + certificateId,
  source_ip: "10.0.0.1",
  vpn_ip: "10.8.0.1",
  started_at: "2026-01-01T00:00:00Z",
  bytes_in: 100,
  bytes_out: 200,
  source: "agent_snapshot",
  confidence: "high",
});

describe("Connections certificate deep link", () => {
  beforeEach(() => {
    mocks.listSessions.mockReset().mockResolvedValue({
      items: [session("s-1", "cert-1"), session("s-2", "cert-2")],
    });
    mocks.listSessionHistory.mockReset().mockResolvedValue({ items: [] });
    mocks.openOp.mockReset();
    mocks.upsertOperation.mockReset();
  });

  it("applies the ?cert= filter to one certificate asset", async () => {
    window.location.hash = "#/admin/connections?cert=cert-1";
    render(
      <RouterProvider>
        <Connections />
      </RouterProvider>,
    );
    await waitFor(() => expect(screen.getByRole("row", { name: /cert-1/ })).toBeInTheDocument());
    expect(screen.queryByRole("row", { name: /cert-2/ })).toBeNull();
    const select = screen.getByRole("combobox", { name: "全部证书" }) as HTMLSelectElement;
    expect(select.value).toBe("cert-1");
    window.location.hash = "";
  });

  it("shows every session without the deep link", async () => {
    window.location.hash = "#/admin/connections";
    render(
      <RouterProvider>
        <Connections />
      </RouterProvider>,
    );
    await waitFor(() => expect(screen.getByRole("row", { name: /cert-1/ })).toBeInTheDocument());
    expect(screen.getByRole("row", { name: /cert-2/ })).toBeInTheDocument();
    const select = screen.getByRole("combobox", { name: "全部证书" }) as HTMLSelectElement;
    expect(select.value).toBe("");
    window.location.hash = "";
  });
});

describe("Connections unattributed session filter", () => {
  // 未归属会话：无关联证书（如认证未完成产生的 UNDEF 记录）。
  const undefSession: ApiSession = {
    ...session("s-undef", ""),
    common_name: "UNDEF",
    source_ip: "172.31.0.1",
    vpn_ip: "",
    bytes_in: 0,
    bytes_out: 0,
  };

  beforeEach(() => {
    window.location.hash = "#/admin/connections";
    mocks.listSessions.mockReset().mockResolvedValue({
      items: [session("s-1", "cert-1"), undefSession],
    });
    mocks.listSessionHistory.mockReset().mockResolvedValue({ items: [] });
    mocks.openOp.mockReset();
    mocks.upsertOperation.mockReset();
  });

  it("hides sessions without a certificate by default", async () => {
    render(
      <RouterProvider>
        <Connections />
      </RouterProvider>,
    );
    await waitFor(() => expect(screen.getByRole("row", { name: /cert-1/ })).toBeInTheDocument());
    expect(screen.queryByText("UNDEF")).toBeNull();
    const checkbox = screen.getByRole("checkbox", { name: "隐藏未归属会话" }) as HTMLInputElement;
    expect(checkbox.checked).toBe(true);
    window.location.hash = "";
  });

  it("shows unattributed sessions when the hide filter is unchecked", async () => {
    render(
      <RouterProvider>
        <Connections />
      </RouterProvider>,
    );
    await waitFor(() => expect(screen.getByRole("row", { name: /cert-1/ })).toBeInTheDocument());
    expect(screen.queryByText("UNDEF")).toBeNull();
    fireEvent.click(screen.getByRole("checkbox", { name: "隐藏未归属会话" }));
    await waitFor(() => expect(screen.getByText("UNDEF")).toBeInTheDocument());
    window.location.hash = "";
  });
});
