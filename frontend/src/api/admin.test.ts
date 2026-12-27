import { beforeEach, describe, expect, it, vi } from "vitest";
import { setCsrfToken } from "./client";
import { saveSystemSettings, type ApiSystemSettings } from "./admin";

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
  updated_by: "u-admin",
  updated_at: "2026-01-01T00:00:00Z",
};

// 与后端 store.SystemSettings 的 json tag 一一对应；后端 PUT 严格解码并拒绝
// 未知字段，同时把缺失字段解码为零值，因此请求体必须完整覆盖全部业务字段。
const expectedKeys = [
  "account_expiry_warn_days",
  "audit_retention_days",
  "backup_retention_days",
  "cert_expiry_warn_days",
  "certificate_limit_per_user",
  "connection_retention_days",
  "default_account_type",
  "login_limit",
  "login_lock_minutes",
  "notification_retention_days",
  "password_min_length",
  "registration_enabled",
  "session_absolute_minutes",
  "session_idle_minutes",
  "temp_account_default_days",
  "traffic_alert_baseline_multiplier",
  "traffic_alert_enabled",
  "traffic_alert_max_rate_mbps",
  "traffic_alert_min_rate_mbps",
  "vpn_auth_fail_limit",
  "vpn_auth_lock_minutes",
];

describe("saveSystemSettings payload", () => {
  beforeEach(() => setCsrfToken("csrf-test"));

  it("sends every business field and drops server-managed fields", async () => {
    let captured: string | undefined;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
        captured = String(init?.body);
        return new Response(JSON.stringify({ ok: true, settings: baseSettings }), { status: 200 });
      }),
    );
    await saveSystemSettings({
      ...baseSettings,
      traffic_alert_enabled: true,
      traffic_alert_baseline_multiplier: 5,
      traffic_alert_min_rate_mbps: 20,
      traffic_alert_max_rate_mbps: 100,
    });
    const body = JSON.parse(captured ?? "{}") as Record<string, unknown>;
    expect(Object.keys(body).sort()).toEqual(expectedKeys);
    expect(body.traffic_alert_enabled).toBe(true);
    expect(body.traffic_alert_baseline_multiplier).toBe(5);
    expect(body.traffic_alert_min_rate_mbps).toBe(20);
    expect(body.traffic_alert_max_rate_mbps).toBe(100);
    expect(body.updated_at).toBeUndefined();
    expect(body.updated_by).toBeUndefined();
    vi.unstubAllGlobals();
  });
});
