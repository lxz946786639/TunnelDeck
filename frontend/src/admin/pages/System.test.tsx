import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import System from "./System";
import { RouterProvider } from "../../lib/router";
import type { ApiSystemSettings } from "../../api/admin";

const mocks = vi.hoisted(() => ({
  getSystemSettings: vi.fn(),
  saveSystemSettings: vi.fn(),
}));

vi.mock("../../api/admin", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../api/admin")>();
  return {
    ...actual,
    getSystemSettings: mocks.getSystemSettings,
    saveSystemSettings: mocks.saveSystemSettings,
  };
});

const baseSettings: ApiSystemSettings = {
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
};

// 异常流量卡片里的三个输入框是页面中仅有的 inputMode="decimal" 输入，
// 按顺序对应基线倍数、告警下限、告警上限。
function trafficInputs(): HTMLInputElement[] {
  return Array.from(document.querySelectorAll<HTMLInputElement>('input[inputmode="decimal"]'));
}

describe("System policies", () => {
  beforeEach(() => {
    window.history.replaceState(null, "", window.location.pathname);
    mocks.getSystemSettings.mockReset().mockResolvedValue({ settings: { ...baseSettings } });
    mocks.saveSystemSettings
      .mockReset()
      .mockResolvedValue({ ok: true, settings: { ...baseSettings } });
  });

  it("renders the traffic alert card with backend defaults", async () => {
    render(
      <RouterProvider>
        <System />
      </RouterProvider>,
    );
    await waitFor(() => expect(screen.getByText("异常流量告警")).toBeInTheDocument());
    const [multiplier, floor, cap] = trafficInputs();
    expect(multiplier.value).toBe("3");
    expect(floor.value).toBe("10");
    expect(cap.value).toBe("0");
    expect(screen.getByRole("checkbox", { name: "启用异常流量告警" })).not.toBeChecked();
  });

  it("blocks saving an out-of-range baseline multiplier", async () => {
    render(
      <RouterProvider>
        <System />
      </RouterProvider>,
    );
    await waitFor(() => expect(screen.getByText("异常流量告警")).toBeInTheDocument());
    const [multiplier] = trafficInputs();
    fireEvent.change(multiplier, { target: { value: "0.5" } });
    fireEvent.click(screen.getByRole("button", { name: /保存/ }));
    await waitFor(() =>
      expect(screen.getByText("异常流量基线倍数必须在 1–1000 之间")).toBeInTheDocument(),
    );
    expect(mocks.saveSystemSettings).not.toHaveBeenCalled();
  });

  it("blocks a cap below the floor and saves valid traffic settings", async () => {
    render(
      <RouterProvider>
        <System />
      </RouterProvider>,
    );
    await waitFor(() => expect(screen.getByText("异常流量告警")).toBeInTheDocument());
    const [multiplier, floor, cap] = trafficInputs();
    fireEvent.change(multiplier, { target: { value: "5" } });
    fireEvent.change(floor, { target: { value: "20" } });
    fireEvent.change(cap, { target: { value: "10" } });
    fireEvent.click(screen.getByRole("button", { name: /保存/ }));
    await waitFor(() =>
      expect(screen.getByText("异常流量告警上限不能低于下限")).toBeInTheDocument(),
    );
    expect(mocks.saveSystemSettings).not.toHaveBeenCalled();

    fireEvent.change(cap, { target: { value: "50" } });
    fireEvent.click(screen.getByRole("checkbox", { name: "启用异常流量告警" }));
    fireEvent.click(screen.getByRole("button", { name: /保存/ }));
    await waitFor(() => expect(mocks.saveSystemSettings).toHaveBeenCalledTimes(1));
    const saved = mocks.saveSystemSettings.mock.calls[0][0] as ApiSystemSettings;
    expect(saved.traffic_alert_enabled).toBe(true);
    expect(saved.traffic_alert_baseline_multiplier).toBe(5);
    expect(saved.traffic_alert_min_rate_mbps).toBe(20);
    expect(saved.traffic_alert_max_rate_mbps).toBe(50);
  });
});
