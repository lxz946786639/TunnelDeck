import { apiBlob, apiFetch } from "./client";
import type {
  ApiAuditEvent,
  ApiCertificateAsset,
  ApiUser,
  ApiCertificateRequest,
  ApiVpnCredential,
  ApiTrashItem,
  ApiCertificateTimeline,
  ApiNotificationPage,
} from "./types";
import type { ApiOperation } from "./types";
export type { ApiOperation } from "./types";
import type {
  ApiEndpointCheck,
  ApiEndpointMonitorSettings,
  ApiEndpointMonitorStats,
} from "./types";
export type {
  ApiEndpointCheck,
  ApiEndpointMonitorSettings,
  ApiEndpointMonitorStats,
} from "./types";
import type { ApiServerRoute, ApiServerStatus, ApiServerConfigDetail } from "./types";

export const listUsers = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiUser[]; next_cursor?: string }>("/users", { signal });
export const listCertificateAssets = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiCertificateAsset[]; next_cursor?: string }>("/certificates", { signal });
export const deleteCertificateAsset = (id: string) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>(`/certificates/${id}`, {
    method: "DELETE",
  });
export const deleteUser = (id: string) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>("/users/" + id, { method: "DELETE" });
export const listTrash = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiTrashItem[]; next_cursor?: string }>("/trash", { signal });
export const restoreTrash = (type: "user" | "certificate", id: string) =>
  apiFetch<{ ok: boolean }>("/trash/" + type + "/" + id + "/restore", { method: "POST" });
export const purgeTrash = (type: "user" | "certificate", id: string) =>
  apiFetch<{ ok: boolean }>("/trash/" + type + "/" + id, { method: "DELETE" });
export const listAuditEvents = () =>
  apiFetch<{ items: ApiAuditEvent[]; next_cursor?: string }>("/audit-events");
export const listOperations = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiOperation[]; next_cursor?: string }>("/operations", { signal });
export const getOperation = (id: string, signal?: AbortSignal) =>
  apiFetch<{ operation: ApiOperation }>("/operations/" + id, { signal });

export type CreateUserInput = {
  username: string;
  display_name?: string;
  password: string;
  role?: "admin" | "user";
  temporary?: boolean;
  valid_until?: string | null;
  note?: string;
};

export type UpdateUserInput = {
  display_name?: string;
  role?: "admin" | "user";
  valid_until?: string | null;
  note?: string;
  real_name?: string;
  verified?: boolean;
};

export type VerificationRequestFilters = {
  state?: string;
  username?: string;
  real_name?: string;
  limit?: number;
};

export const listVerificationRequests = (filters: VerificationRequestFilters = {}, signal?: AbortSignal) => {
  const params = new URLSearchParams();
  if (filters.state) params.set("state", filters.state);
  if (filters.username?.trim()) params.set("username", filters.username.trim());
  if (filters.real_name?.trim()) params.set("real_name", filters.real_name.trim());
  if (filters.limit) params.set("limit", String(filters.limit));
  const query = params.toString();
  return apiFetch<{ items: import("./types").ApiUserVerificationRequest[]; next_cursor?: string }>(
    "/user-verifications" + (query ? "?" + query : ""),
    { signal },
  );
};
export const reviewVerificationRequest = (id: string, action: "approve" | "reject", reviewNote: string) =>
  apiFetch<{ ok: boolean; user: ApiUser; state: "approved" | "rejected"; review_note: string }>(
    `/user-verifications/${id}/${action}`,
    { method: "POST", body: JSON.stringify({ review_note: reviewNote }) },
  );

export const createUser = (input: CreateUserInput) =>
  apiFetch<{ user: ApiUser }>("/users", { method: "POST", body: JSON.stringify(input) });

export const updateUser = (id: string, input: UpdateUserInput) =>
  apiFetch<{ user: ApiUser }>(`/users/${id}`, { method: "PUT", body: JSON.stringify(input) });

export const disableUser = (id: string) =>
  apiFetch<{ ok: boolean; state: string; operation_id: string; operation: ApiOperation }>(`/users/${id}/disable`, { method: "POST" });

export const restoreUser = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/users/${id}/restore`, { method: "POST" });

export const renewUser = (id: string, days: number) =>
  apiFetch<{ ok: boolean; user: ApiUser }>(`/users/${id}/renew`, {
    method: "POST",
    body: JSON.stringify({ days }),
  });

export const resetUserPassword = (id: string, password: string) =>
  apiFetch<{ ok: boolean }>(`/users/${id}/password-reset`, {
    method: "POST",
    body: JSON.stringify({ password }),
  });

export const disableCertificateAsset = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/certificates/${id}/disable`, { method: "POST" });

export const restoreCertificateAsset = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/certificates/${id}/restore`, { method: "POST" });

export const getCertificateVpnCredential = (id: string) =>
  apiFetch<{ credential: ApiVpnCredential }>(`/certificates/${id}/vpn-credential`);

export const revealInitialCertificateAssetVpnPassword = (id: string) =>
  apiFetch<{ username: string; password: string; password_status: string }>(
    `/certificates/${id}/vpn-credential/initial-password`,
  );

export const setCertificateAssetVpnPassword = (
  id: string,
  input: { mode: "auto" | "manual"; password?: string },
) =>
  apiFetch<{ ok: boolean; username: string; password?: string; password_status: string }>(
    `/certificates/${id}/vpn-credential/password`,
    { method: "POST", body: JSON.stringify(input) },
  );

export const unlockCertificateVpnCredential = (id: string) =>
  apiFetch<{ ok: boolean }>(`/certificates/${id}/vpn-credential/unlock`, { method: "POST" });

export type CreateOperationInput = {
  type: string;
  target_type: string;
  target_id?: string | null;
  input?: Record<string, unknown>;
};

export const createOperation = (input: CreateOperationInput, idempotencyKey?: string) =>
  apiFetch<{ operation_id: string; operation: ApiOperation; replayed?: boolean }>("/operations", {
    method: "POST",
    body: JSON.stringify(input),
    headers: idempotencyKey ? { "Idempotency-Key": idempotencyKey } : undefined,
  });

export function watchOperation(
  id: string,
  onUpdate: (operation: ApiOperation) => void,
  onError?: (error: unknown) => void,
) {
  let stopped = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let controller: AbortController | null = null;
  const terminal = [
    "succeeded",
    "failed",
    "rolled_back",
    "partially_failed",
    "manual_recovery_required",
    "cancelled",
  ];
  const poll = async () => {
    if (stopped) return;
    if (document.visibilityState !== "visible") {
      timer = setTimeout(poll, 2000);
      return;
    }
    controller = new AbortController();
    try {
      const result = await getOperation(id, controller.signal);
      if (stopped || controller.signal.aborted) return;
      onUpdate(result.operation);
      if (!terminal.includes(result.operation.state)) timer = setTimeout(poll, 1500);
    } catch (error) {
      if (!stopped && !controller.signal.aborted) {
        onError?.(error);
        timer = setTimeout(poll, 3000);
      }
    }
  };
  const onVisibility = () => {
    if (document.visibilityState === "visible" && !stopped) {
      if (timer) clearTimeout(timer);
      void poll();
    }
  };
  document.addEventListener("visibilitychange", onVisibility);
  void poll();
  return () => {
    stopped = true;
    controller?.abort();
    if (timer) clearTimeout(timer);
    document.removeEventListener("visibilitychange", onVisibility);
  };
}

import type {
  ApiSession,
  ApiTrafficSummary,
  ApiTrafficPoint,
  ApiTrafficRank,
  ApiAlert,
  ApiBackupRecord,
  ApiNetworkDefaults,
  ApiHostProbeResult,
  ApiPoolUsage,
  ApiPoolAvailable,
  ApiPolicyRevision,
  ApiClientPackage,
  ApiDiagnostic,
  ApiLogEntry,
} from "./types";

export const listSessions = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiSession[]; next_cursor?: string }>("/sessions/active", { signal });
export const listSessionHistory = () =>
  apiFetch<{ items: ApiSession[]; next_cursor?: string }>("/sessions");
export const trafficSummary = (window = "day") =>
  apiFetch<{ summary: ApiTrafficSummary }>("/traffic/summary?window=" + window);
export const getAlert = (id: string) =>
  apiFetch<{ alert: ApiAlert }>("/alerts/" + id);export const listAlerts = (state = "", signal?: AbortSignal) =>
  apiFetch<{ items: ApiAlert[]; next_cursor?: string }>(
    "/alerts" + (state ? "?state=" + state : ""),
    { signal },
  );
export type NotificationQuery = {
  type?: "all" | "certificate_request" | "user_verification" | "alert" | "operation";
  status?: "all" | "active" | "resolved";
  limit?: number;
  offset?: number;
  priority?: boolean;
};
export const listNotifications = (query: NotificationQuery = {}, signal?: AbortSignal) => {
  const params = new URLSearchParams();
  if (query.type && query.type !== "all") params.set("type", query.type);
  if (query.status && query.status !== "all") params.set("status", query.status);
  if (query.limit) params.set("limit", String(query.limit));
  if (query.offset) params.set("offset", String(query.offset));
  if (query.priority) params.set("priority", "true");
  const suffix = params.size ? "?" + params.toString() : "";
  return apiFetch<ApiNotificationPage>("/notifications" + suffix, { signal });
};
export const markNotificationsRead = (id?: string) =>
  apiFetch<{ ok: boolean }>("/notifications/read", {
    method: "POST",
    body: JSON.stringify(id ? { id } : { all: true }),
  });
export const deleteNotification = (id: string) =>
  apiFetch<{ ok: boolean }>("/notifications/" + id, { method: "DELETE" });
export const deleteResolvedNotifications = () =>
  apiFetch<{ ok: boolean; deleted: number }>("/notifications/resolved", { method: "DELETE" });
export const ackAlert = (id: string) =>
  apiFetch<{ ok: boolean }>(`/alerts/${id}/ack`, { method: "POST" });
export const resolveAlert = (id: string, note = "") =>
  apiFetch<{ ok: boolean }>(`/alerts/${id}/resolve`, {
    method: "POST",
    body: JSON.stringify({ note }),
  });
export const listBackups = () =>
  apiFetch<{ items: ApiBackupRecord[]; next_cursor?: string }>("/backups");
export const getNetworkDefaults = (signal?: AbortSignal) =>
  apiFetch<{ defaults: ApiNetworkDefaults }>("/network/defaults", { signal });
export type ApiSystemSettings = {
  temp_cert_enabled?: boolean;
  temp_cert_allowed_routes?: string[];
  temp_cert_validity_hours?: number;
  temp_cert_limit_per_user?: number;
  default_account_type: "long" | "temp";
  temp_account_default_days: number;
  certificate_limit_per_user: number;
  password_min_length: number;
  cert_expiry_warn_days: number[];
  account_expiry_warn_days: number;
  session_idle_minutes: number;
  session_absolute_minutes: number;
  login_limit: number;
  login_lock_minutes: number;
  vpn_auth_fail_limit: number;
  vpn_auth_lock_minutes: number;
  audit_retention_days: number;
  connection_retention_days: number;
  backup_retention_days: number;
  notification_retention_days: number;
  registration_enabled: boolean;
  traffic_alert_enabled: boolean;
  traffic_alert_baseline_multiplier: number;
  traffic_alert_min_rate_mbps: number;
  traffic_alert_max_rate_mbps: number;
  updated_by?: string;
  updated_at: string;
};
export const getSystemSettings = () =>
  apiFetch<{ settings: ApiSystemSettings }>("/system/settings");
export type ApiTempCertificateSettings = {
  temp_cert_enabled: boolean;
  temp_cert_allowed_routes: string[];
  temp_cert_validity_hours: number;
  temp_cert_limit_per_user: number;
};
export const getTempCertificateSettings = () =>
  apiFetch<{ settings: ApiTempCertificateSettings }>("/system/temp-certificate-settings");
export const saveTempCertificateSettings = (settings: ApiTempCertificateSettings) =>
  apiFetch<{ ok: boolean; settings: ApiTempCertificateSettings }>("/system/temp-certificate-settings", {
    method: "PUT",
    body: JSON.stringify(settings),
  });

export const saveSystemSettings = (settings: ApiSystemSettings) =>
  apiFetch<{ ok: boolean; settings: ApiSystemSettings }>("/system/settings", {
    method: "PUT",
    body: JSON.stringify({
      default_account_type: settings.default_account_type,
      temp_account_default_days: settings.temp_account_default_days,
      certificate_limit_per_user: settings.certificate_limit_per_user,
      password_min_length: settings.password_min_length,
      cert_expiry_warn_days: settings.cert_expiry_warn_days,
      account_expiry_warn_days: settings.account_expiry_warn_days,
      session_idle_minutes: settings.session_idle_minutes,
      session_absolute_minutes: settings.session_absolute_minutes,
      login_limit: settings.login_limit,
      login_lock_minutes: settings.login_lock_minutes,
      vpn_auth_fail_limit: settings.vpn_auth_fail_limit,
      vpn_auth_lock_minutes: settings.vpn_auth_lock_minutes,
      audit_retention_days: settings.audit_retention_days,
      connection_retention_days: settings.connection_retention_days,
      backup_retention_days: settings.backup_retention_days,
      notification_retention_days: settings.notification_retention_days,
      registration_enabled: settings.registration_enabled,
    }),
  });

export type ApiClientEndpoint = { remote_host: string; remote_port: number; updated_at?: string };
/** 生效接入地址：saved=已保存配置，auto=运行时探测的默认值（未保存）。 */
export type ApiClientEndpointEffective = {
  remote_host: string;
  remote_port: number;
  source: "saved" | "auto";
};
export const getClientEndpoint = (signal?: AbortSignal) =>
  apiFetch<{
    endpoint: ApiClientEndpoint | null;
    configured: boolean;
    effective: ApiClientEndpointEffective | null;
  }>("/client-endpoint", { signal });
export const saveClientEndpoint = (host: string, port: number) =>
  apiFetch<{ ok: boolean; configured: boolean; endpoint: ApiClientEndpoint }>("/client-endpoint", {
    method: "PUT",
    body: JSON.stringify({ remote_host: host, remote_port: port }),
  });
/** 手动连通性测试：即时结果，不落库。 */
export const testClientEndpoint = () =>
  apiFetch<{
    ok: boolean;
    latency_ms: number;
    error: string;
    remote_host: string;
    remote_port: number;
    source: "saved" | "auto";
    checked_at: string;
  }>("/client-endpoint/test", { method: "POST" });
export const getEndpointMonitor = (signal?: AbortSignal) =>
  apiFetch<{ settings: ApiEndpointMonitorSettings; stats: ApiEndpointMonitorStats }>(
    "/client-endpoint/monitor",
    { signal },
  );
export const saveEndpointMonitor = (enabled: boolean, intervalSeconds: number, windowDays: number) =>
  apiFetch<{ ok: boolean; settings: ApiEndpointMonitorSettings }>("/client-endpoint/monitor", {
    method: "PUT",
    body: JSON.stringify({ enabled, interval_seconds: intervalSeconds, window_days: windowDays }),
  });
export const discoverNetwork = () => apiFetch<{ probe: ApiHostProbeResult }>("/network/discover");
export const runNetworkDiscover = () =>
  apiFetch<{ probe: ApiHostProbeResult }>("/network/discover/run", { method: "POST" });
export const saveNetworkDefaults = (defaults: ApiNetworkDefaults) =>
  apiFetch<{ ok: boolean }>("/network/defaults", {
    method: "POST",
    body: JSON.stringify(defaults),
  });

export const getServiceStatus = (signal?: AbortSignal) =>
  apiFetch<ApiServerStatus>("/server/status", { signal });
export const getServerConfigDetail = (signal?: AbortSignal) =>
  apiFetch<ApiServerConfigDetail>("/server/config/detail", { signal });
export const listServerRoutes = (signal?: AbortSignal) =>
  apiFetch<{ routes: ApiServerRoute[] }>("/server/routes", { signal });
export const createServerRoute = (cidr: string) =>
  apiFetch<{ route: ApiServerRoute }>("/server/routes", {
    method: "POST",
    body: JSON.stringify({ cidr }),
  });
export const importServerRoutes = (cidrs: string[]) =>
  apiFetch<{ imported: ApiServerRoute[]; count: number }>("/server/routes/import", {
    method: "POST",
    body: JSON.stringify({ cidrs }),
  });
export const deleteServerRoute = (id: string) =>
  apiFetch<{ deleted: boolean; id: string }>("/server/routes/" + id, { method: "DELETE" });
export const getPoolUsage = () => apiFetch<{ pool: ApiPoolUsage }>("/network/pool");
export const getPoolAvailable = () => apiFetch<ApiPoolAvailable>("/network/pool/available");
export const getCertificateAssetTimeline = (id: string, signal?: AbortSignal) =>
  apiFetch<ApiCertificateTimeline>(`/certificates/${id}/timeline`, { signal });
export const getCertificateAssetRoutingPolicy = (id: string) =>
  apiFetch<{
    certificate_id: string;
    active_policy?: ApiPolicyRevision;
    revisions?: ApiPolicyRevision[];
  }>(`/certificates/${id}/routing-policy`);
export const previewRoutingPolicy = (id: string, policy: Record<string, unknown>) =>
  apiFetch<{ policy: Record<string, unknown> }>(`/certificates/${id}/routing-policy/preview`, {
    method: "POST",
    body: JSON.stringify(policy),
  });
export const applyRoutingPolicy = (id: string, policy: Record<string, unknown>) =>
  apiFetch<{ operation_id: string; operation: ApiOperation; revision?: ApiPolicyRevision }>(
    `/certificates/${id}/routing-policy`,
    { method: "POST", body: JSON.stringify(policy) },
  );
export const getCertificateAssetIPAllocation = (id: string) =>
  apiFetch<{ certificate_id: string; allocated: boolean; address?: string }>(
    `/certificates/${id}/ip-allocation`,
  );
export const disconnectSession = (id: string) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>(`/sessions/${id}/disconnect`, {
    method: "POST",
  });
export const listClientPackages = (state = "") =>
  apiFetch<{ items: ApiClientPackage[]; next_cursor?: string }>(
    "/client-packages" + (state ? "?state=" + state : ""),
  );
export const createClientPackageUpload = (input: {
  file: File;
  platform: string;
  name: string;
  version: string;
  description?: string;
}) => {
  const form = new FormData();
  form.set("archive", input.file);
  form.set("platform", input.platform);
  form.set("name", input.name);
  form.set("version", input.version);
  form.set("description", input.description || "");
  return apiFetch<{ package: ApiClientPackage }>("/client-packages/upload", {
    method: "POST",
    body: form,
  });
};

export const createClientPackageLink = (input: {
  platform: string;
  name: string;
  version: string;
  external_url: string;
  description?: string;
}) =>
  apiFetch<{ package: ApiClientPackage }>("/client-packages/link", {
    method: "POST",
    body: JSON.stringify(input),
  });

export const updateClientPackage = (
  id: string,
  input: { name: string; version: string; description?: string; external_url?: string },
) =>
  apiFetch<{ package: ApiClientPackage }>(`/client-packages/${id}/update`, {
    method: "POST",
    body: JSON.stringify(input),
  });

export const listCertificateRequests = () =>
  apiFetch<{ items: ApiCertificateRequest[]; next_cursor?: string }>("/certificate-requests?limit=100");
export const reviewCertificateRequest = (
  id: string,
  action: "approve" | "reject",
  config?: Record<string, unknown>,
) =>
  apiFetch<{ ok: boolean; state: string; operation_id?: string; issue_error?: string }>(
    `/certificate-requests/${id}/${action}`,
    {
      method: "POST",
      body: config ? JSON.stringify(config) : undefined,
    },
  );

export type CertificateAction = "renew" | "rotate" | "revoke";
export type CertificateActionInput = {
  expected_version_id: string;
  validity_days?: number;
  vpn_credential_mode?: "keep" | "auto" | "manual";
  vpn_password?: string;
};
export const certificateAction = (
  id: string,
  action: CertificateAction,
  input?: CertificateActionInput,
) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>(`/certificates/${id}/${action}`, {
    method: "POST",
    body: input ? JSON.stringify(input) : undefined,
  });

export const restartServer = () =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>("/server/restart", {
    method: "POST",
  });

export const trafficSeries = (window = "day") =>
  apiFetch<{ window: string; items: ApiTrafficPoint[]; unit: string }>(
    "/traffic/series?window=" + window,
  );
export const trafficRanks = (window = "day", groupBy: "certificate" | "user" = "certificate", limit = 5) =>
  apiFetch<{ window: string; group_by: "certificate" | "user"; items: ApiTrafficRank[]; next_cursor?: string }>(
    "/traffic/ranks?" + new URLSearchParams({ window, group_by: groupBy, limit: String(limit) }),
  );

export const listLogs = (source = "openvpn", limit = 200, after = "") => {
  const query = new URLSearchParams({ source, limit: String(limit) });
  if (after) query.set("after", after);
  return apiFetch<{
    items: ApiLogEntry[];
    next_cursor?: string;
    truncated?: boolean;
    redacted?: boolean;
  }>("/logs?" + query.toString()).then((result) => ({ ...result, items: result.items ?? [] }));
};

export const runDiagnostic = (check: string) =>
  apiFetch<ApiDiagnostic>(`/diagnostics/${check}`, { method: "POST" });

export type BackupRestoreResponse = { operation_id: string; operation: ApiOperation };
export const verifyBackup = (id: string) =>
  apiFetch<{ ok: boolean; sha256: string }>(`/backups/${id}/verify`, { method: "POST" });
export const restoreBackup = (id: string, confirm: boolean) =>
  apiFetch<BackupRestoreResponse>(`/backups/${id}/restore`, {
    method: "POST",
    body: JSON.stringify({ confirm }),
  });
export const uploadBackup = (file: File, sha256: string) => {
  const form = new FormData();
  form.set("archive", file);
  form.set("sha256", sha256);
  return apiFetch<{ backup_id: string; operation_id: string; sha256: string }>(
    "/backups/restore-upload",
    { method: "POST", body: form },
  );
};

export const downloadBackup = (id: string) => apiBlob(`/backups/${id}/download`);

export const publishClientPackage = (id: string) =>
  apiFetch<{ ok: boolean }>(`/client-packages/${id}/publish`, { method: "POST" });
export const withdrawClientPackage = (id: string) =>
  apiFetch<{ ok: boolean }>(`/client-packages/${id}/withdraw`, { method: "POST" });

export type ApiServerConfigRevision = {
  id: string;
  version: number;
  values: Record<string, unknown> | null;
  diff: unknown;
  precheck: unknown;
  state: string;
  previous_id?: string;
  created_by?: string;
  created_at: string;
  applied_at?: string;
};
export const listServerConfigRevisions = () =>
  apiFetch<{ items: ApiServerConfigRevision[]; next_cursor?: string }>("/server/config/revisions");
// 删除草稿配置版本；仅 draft 状态可删，已应用版本用于回滚不可删除。
export const deleteServerConfigRevision = (revisionId: string) =>
  apiFetch<{ ok: boolean; id: string }>(`/server/config/revisions/${revisionId}`, { method: "DELETE" });
export const getServerConfigDefaults = () =>
  apiFetch<{ values: Record<string, unknown> }>("/server/config/defaults");
export const previewServerConfig = (values: Record<string, unknown>) =>
  apiFetch<{
    precheck: { status: string; values: Record<string, unknown>; agent?: unknown };
    revision_id: string;
    revision: ApiServerConfigRevision;
  }>("/server/config/preview", { method: "POST", body: JSON.stringify({ values }) });
export const applyServerConfig = (revisionId: string) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>("/server/config/apply", {
    method: "POST",
    body: JSON.stringify({ revision_id: revisionId }),
  });
export const rollbackServerConfig = () =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>("/server/config/rollback", {
    method: "POST",
  });

export type ApiNatActual = {
  exists: boolean;
  chain: string;
  forward_enabled: boolean;
  probed_at?: string | null;
  stale: boolean;
};
export type ApiNatStatus = {
  nat: {
    enabled: boolean;
    chain: string;
    expected: { enabled: boolean; chain: string; forward_enabled: boolean };
    actual: ApiNatActual;
  };
};
export const getNatStatus = () => apiFetch<ApiNatStatus>("/network/nat");
export const probeHostNat = () =>
  apiFetch<{ nat: ApiNatActual }>("/network/nat/probe", { method: "POST" });
export const applyHostNat = () =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>("/network/nat/apply", {
    method: "POST",
  });
export const applyNetworkDefaults = (certificateIds: string[]) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>("/network/apply", {
    method: "POST",
    body: JSON.stringify({ certificate_ids: certificateIds }),
  });

export type CertificateIssueInput = {
  user_id?: string | null;
  certificate_id?: string | null;
  name: string;
  platform?: string;
  device_description?: string;
  note?: string;
  policy?: Record<string, unknown>;
  fixed_ip?: string;
  purpose?: string;
  validity_days?: number;
  vpn_credential_mode?: "auto" | "manual";
  vpn_password?: string;
  policy_revision_id?: string;
  requested_route_cidrs?: string[];
  coverage_exception_note?: string;
};
export const issueCertificate = (input: CertificateIssueInput, idempotencyKey?: string) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>("/certificates/issue", {
    method: "POST",
    body: JSON.stringify(input),
    headers: idempotencyKey ? { "Idempotency-Key": idempotencyKey } : undefined,
  });
export const issuancePreview = (input: Omit<CertificateIssueInput, "purpose">) =>
  apiFetch<{ blockers: string[]; policy: Record<string, unknown>; quota: { limit: number } }>(
    "/certificates/issuance-preview",
    { method: "POST", body: JSON.stringify(input) },
  );

export type ImportPreviewItem = {
  row: number;
  username: string;
  display_name: string;
  valid: boolean;
  error: Record<string, unknown>;
};
export const previewUserImport = (csv: string) =>
  apiFetch<{ items: ImportPreviewItem[]; total: number; duplicates: number }>(
    "/users/import/preview",
    {
      method: "POST",
      body: JSON.stringify({ csv }),
    },
  );
export const applyUserImport = (batchId: string, csv: string) =>
  apiFetch<{ imported: number; skipped: number; errors: { row: number; error: string }[] }>(
    "/users/import/apply",
    {
      method: "POST",
      body: JSON.stringify({ batch_id: batchId, csv }),
    },
  );

export const downloadCertificateAssetProfile = (id: string) =>
  apiBlob("/certificates/" + id + "/profile-download", { method: "POST" });
