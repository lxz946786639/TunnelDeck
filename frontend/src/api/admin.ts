import { apiBlob, apiFetch } from "./client";
import type {
  ApiAuditEvent,
  ApiDevice,
  ApiUser,
  ApiDeviceRequest,
  ApiVpnCredential,
  ApiTrashItem,
} from "./types";
import type { ApiOperation } from "./types";
export type { ApiOperation } from "./types";

export const listUsers = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiUser[]; next_cursor?: string }>("/users", { signal });
export const listDevices = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiDevice[]; next_cursor?: string }>("/devices", { signal });
export const deleteDevice = (id: string) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>(`/devices/${id}`, {
    method: "DELETE",
  });
export const deleteUser = (id: string) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>("/users/" + id, { method: "DELETE" });
export const listTrash = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiTrashItem[]; next_cursor?: string }>("/trash", { signal });
export const restoreTrash = (type: "user" | "device", id: string) =>
  apiFetch<{ ok: boolean }>("/trash/" + type + "/" + id + "/restore", { method: "POST" });
export const purgeTrash = (type: "user" | "device", id: string) =>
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
};

export const createUser = (input: CreateUserInput) =>
  apiFetch<{ user: ApiUser }>("/users", { method: "POST", body: JSON.stringify(input) });

export const updateUser = (id: string, input: UpdateUserInput) =>
  apiFetch<{ user: ApiUser }>(`/users/${id}`, { method: "PUT", body: JSON.stringify(input) });

export const disableUser = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/users/${id}/disable`, { method: "POST" });

export const restoreUser = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/users/${id}/restore`, { method: "POST" });

export const resetUserPassword = (id: string, password: string) =>
  apiFetch<{ ok: boolean }>(`/users/${id}/password-reset`, {
    method: "POST",
    body: JSON.stringify({ password }),
  });

export type CreateDeviceInput = {
  user_id?: string | null;
  name: string;
  platform?: string;
  note?: string;
};

export const createDevice = (input: CreateDeviceInput) =>
  apiFetch<{ device: ApiDevice }>("/devices", { method: "POST", body: JSON.stringify(input) });

export const disableDevice = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/devices/${id}/disable`, { method: "POST" });

export const restoreDevice = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/devices/${id}/restore`, { method: "POST" });

export const getDeviceVpnCredential = (id: string) =>
  apiFetch<{ credential: ApiVpnCredential }>(`/devices/${id}/vpn-credential`);

export const revealInitialDeviceVpnPassword = (id: string) =>
  apiFetch<{ username: string; password: string; password_status: string }>(
    `/devices/${id}/vpn-credential/initial-password`,
  );

export const setDeviceVpnPassword = (
  id: string,
  input: { mode: "auto" | "manual"; password?: string },
) =>
  apiFetch<{ ok: boolean; username: string; password?: string; password_status: string }>(
    `/devices/${id}/vpn-credential/password`,
    { method: "POST", body: JSON.stringify(input) },
  );

export const unlockDeviceVpnCredential = (id: string) =>
  apiFetch<{ ok: boolean }>(`/devices/${id}/vpn-credential/unlock`, { method: "POST" });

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
  ApiNotification,
  ApiBackupRecord,
  ApiNetworkDefaults,
  ApiHostProbeResult,
  ApiPoolUsage,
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
export const listAlerts = (state = "", signal?: AbortSignal) =>
  apiFetch<{ items: ApiAlert[]; next_cursor?: string }>(
    "/alerts" + (state ? "?state=" + state : ""),
    { signal },
  );
export const listNotifications = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiNotification[]; unread_count: number }>("/notifications", { signal });
export const markNotificationsRead = (key?: string) =>
  apiFetch<{ ok: boolean }>("/notifications/read", {
    method: "POST",
    body: JSON.stringify(key ? { key } : { all: true }),
  });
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
  default_account_type: "long" | "temp";
  temp_account_default_days: number;
  device_limit_per_user: number;
  password_min_length: number;
  cert_expiry_warn_days: number[];
  session_idle_minutes: number;
  session_absolute_minutes: number;
  login_limit: number;
  login_lock_minutes: number;
  audit_retention_days: number;
  connection_retention_days: number;
  backup_retention_days: number;
  rpo_target: string;
  rto_target: string;
  updated_by?: string;
  updated_at: string;
};
export const getSystemSettings = () =>
  apiFetch<{ settings: ApiSystemSettings }>("/system/settings");
export const saveSystemSettings = (settings: ApiSystemSettings) =>
  apiFetch<{ ok: boolean; settings: ApiSystemSettings }>("/system/settings", {
    method: "PUT",
    body: JSON.stringify({
      default_account_type: settings.default_account_type,
      temp_account_default_days: settings.temp_account_default_days,
      device_limit_per_user: settings.device_limit_per_user,
      password_min_length: settings.password_min_length,
      cert_expiry_warn_days: settings.cert_expiry_warn_days,
      session_idle_minutes: settings.session_idle_minutes,
      session_absolute_minutes: settings.session_absolute_minutes,
      login_limit: settings.login_limit,
      login_lock_minutes: settings.login_lock_minutes,
      audit_retention_days: settings.audit_retention_days,
      connection_retention_days: settings.connection_retention_days,
      backup_retention_days: settings.backup_retention_days,
      rpo_target: settings.rpo_target,
      rto_target: settings.rto_target,
    }),
  });

export type ApiClientEndpoint = { remote_host: string; remote_port: number; updated_at?: string };
export const getClientEndpoint = () =>
  apiFetch<{ endpoint: ApiClientEndpoint | null; configured: boolean }>("/client-endpoint");
export const saveClientEndpoint = (host: string, port: number) =>
  apiFetch<{ ok: boolean; configured: boolean; endpoint: ApiClientEndpoint }>("/client-endpoint", {
    method: "PUT",
    body: JSON.stringify({ remote_host: host, remote_port: port }),
  });
export const discoverNetwork = () => apiFetch<{ probe: ApiHostProbeResult }>("/network/discover");
export const runNetworkDiscover = () =>
  apiFetch<{ probe: ApiHostProbeResult }>("/network/discover/run", { method: "POST" });
export const saveNetworkDefaults = (defaults: ApiNetworkDefaults) =>
  apiFetch<{ ok: boolean }>("/network/defaults", {
    method: "POST",
    body: JSON.stringify(defaults),
  });
export const getPoolUsage = () => apiFetch<{ pool: ApiPoolUsage }>("/network/pool");
export const getDeviceRoutingPolicy = (id: string) =>
  apiFetch<{
    device_id: string;
    active_policy?: ApiPolicyRevision;
    revisions?: ApiPolicyRevision[];
  }>(`/devices/${id}/routing-policy`);
export const previewRoutingPolicy = (id: string, policy: Record<string, unknown>) =>
  apiFetch<{ policy: Record<string, unknown> }>(`/devices/${id}/routing-policy/preview`, {
    method: "POST",
    body: JSON.stringify(policy),
  });
export const applyRoutingPolicy = (id: string, policy: Record<string, unknown>) =>
  apiFetch<{ operation_id: string; operation: ApiOperation; revision?: ApiPolicyRevision }>(
    `/devices/${id}/routing-policy`,
    { method: "POST", body: JSON.stringify(policy) },
  );
export const getDeviceIPAllocation = (id: string) =>
  apiFetch<{ device_id: string; allocated: boolean; address?: string }>(
    `/devices/${id}/ip-allocation`,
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

export const listDeviceRequests = () =>
  apiFetch<{ items: ApiDeviceRequest[]; next_cursor?: string }>("/device-requests");
export const reviewDeviceRequest = (
  id: string,
  action: "approve" | "reject",
  config?: Record<string, unknown>,
) =>
  apiFetch<{ ok: boolean; state: string; operation_id?: string; issue_error?: string }>(
    `/device-requests/${id}/${action}`,
    {
      method: "POST",
      body: config ? JSON.stringify(config) : undefined,
    },
  );

export type CertificateAction = "renew" | "rotate" | "revoke";
export type CertificateActionInput = {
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
export const applyNetworkDefaults = (deviceIds: string[]) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>("/network/apply", {
    method: "POST",
    body: JSON.stringify({ device_ids: deviceIds }),
  });

export type CertificateIssueInput = {
  user_id?: string | null;
  device_id?: string | null;
  name: string;
  platform?: string;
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
export const issueCertificate = (input: CertificateIssueInput) =>
  apiFetch<{ operation_id: string; operation: ApiOperation }>("/certificates/issue", {
    method: "POST",
    body: JSON.stringify(input),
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

export const downloadDeviceProfile = (id: string) =>
  apiBlob("/devices/" + id + "/profile-download", { method: "POST" });
