import { useEffect, useState } from "react";
import { getSystemSettings } from "../api/admin";
import { mySystemSettings } from "../api/portal";
import { useSession } from "./session";
import type { ApiSystemSettings } from "../api/admin";

/**
 * 全局策略（系统设置）。后端是唯一事实源：这里只做模块级缓存，
 * 加载失败或无权限时返回 null，调用方使用与后端一致的默认值兜底。
 */
export const SYSTEM_SETTINGS_DEFAULTS: ApiSystemSettings = {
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
  traffic_alert_enabled: true,
  traffic_alert_baseline_multiplier: 3,
  traffic_alert_min_rate_mbps: 10,
  traffic_alert_max_rate_mbps: 100,
  updated_at: "",
};

type Cache = {
  settings: ApiSystemSettings | null;
  pending: Promise<ApiSystemSettings | null> | null;
};

const cache: Cache = { settings: null, pending: null };

/** 拉取全局策略；403（非管理员）静默返回 null，其它错误抛出。 */
async function loadSystemSettings(force = false): Promise<ApiSystemSettings | null> {
  if (!force && cache.settings) return cache.settings;
  if (!force && cache.pending) return cache.pending;
  cache.pending = getSystemSettings()
    .then((res) => {
      cache.settings = res.settings;
      cache.pending = null;
      return res.settings;
    })
    .catch((cause) => {
      cache.pending = null;
      const status = (cause as { status?: number })?.status;
      if (status === 403 || status === 401) return null;
      throw cause;
    });
  return cache.pending;
}

/** 保存成功后刷新缓存，让本页与其它页面立即看到新值。 */
export function invalidateSystemSettings() {
  cache.settings = null;
}

export function useSystemSettings() {
  // useSession() can be null outside a SessionProvider (e.g. isolated page
  // renders in tests); treat a missing session as "not admin".
  const session = useSession()?.session;
  // /api/v1/system/settings is admin-only: non-admin callers must not hit it
  // at all (the browser console logs the 403 even though the fetch is caught
  // below). They fall back to the defaults plus the portal endpoint instead.
  // Gating on the role also keeps a stale admin cache from leaking into a
  // portal session after an in-tab account switch.
  const isAdmin = session?.role === "admin";
  const [settings, setSettings] = useState<ApiSystemSettings | null>(
    isAdmin ? cache.settings : null,
  );
  useEffect(() => {
    if (!isAdmin) return;
    let cancelled = false;
    void loadSystemSettings().then((value) => {
      if (!cancelled && value) setSettings(value);
    });
    return () => {
      cancelled = true;
    };
  }, [isAdmin]);
  const merged = settings ?? SYSTEM_SETTINGS_DEFAULTS;
  // The admin-only settings response does not carry temporary certificate
  // configuration; read the portal endpoint so both pages share one source.
  const [portalTemp, setPortalTemp] = useState<Partial<ApiSystemSettings>>({});
  useEffect(() => {
    let cancelled = false;
    void mySystemSettings()
      .then((res) => {
        if (!cancelled) setPortalTemp(res.settings);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
  }, []);
  return { ...merged, ...portalTemp };
}
