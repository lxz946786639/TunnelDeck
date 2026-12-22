import { apiBlob, apiFetch } from "./client";
import type {
  ApiDevice,
  ApiSession,
  ApiTrafficSummary,
  ApiDeviceRequest,
  ApiVpnCredential,
  ApiOneTimeCredential,
  ApiAuditEvent,
  ApiOperation,
} from "./types";

export const myDevices = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiDevice[]; next_cursor?: string }>("/me/devices", { signal });
export const mySessions = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiSession[]; next_cursor?: string }>("/me/sessions", { signal });
export const myTraffic = (window = "day", signal?: AbortSignal) =>
  apiFetch<{ summary: ApiTrafficSummary }>("/me/traffic?window=" + window, { signal });
export const myDeviceRequests = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiDeviceRequest[]; next_cursor?: string }>("/me/device-requests", { signal });

// 申请详情 + 处理记录：安全字段子集、审计轨迹与签发任务时间线。
export type ApiDeviceRequestDetail = {
  request: Omit<
    ApiDeviceRequest,
    "policy" | "credential_delivery_ready" | "reviewed_by" | "user_id"
  >;
  audits: ApiAuditEvent[];
  operations: ApiOperation[];
};
export const myDeviceRequestDetail = (requestId: string) =>
  apiFetch<ApiDeviceRequestDetail>("/me/device-requests/" + requestId);

export type SubmitDeviceRequestInput = {
  kind: string;
  device_id?: string;
  device_name: string;
  platform?: string;
  reason?: string;
  validity_days: number;
  vpn_credential_mode: "auto" | "manual";
  vpn_password?: string;
  fixed_ip?: string;
  requested_fixed_ip?: string;
  requested_route_cidrs?: string[];
};
export const submitDeviceRequest = (input: SubmitDeviceRequestInput) =>
  apiFetch<{ request: ApiDeviceRequest }>("/me/device-requests", {
    method: "POST",
    body: JSON.stringify(input),
  });
export type ApiDeviceCertificate = {
  id: string;
  common_name?: string;
  serial: string;
  state: string;
  not_before?: string;
  not_after?: string;
  issued_at: string;
  revoked_at?: string;
  config_ready: boolean;
};
export const myDeviceCertificates = (deviceId: string) =>
  apiFetch<{ items: ApiDeviceCertificate[]; next_cursor?: string }>(
    "/me/devices/" + deviceId + "/certificates",
  );
export const renameMyDevice = (deviceId: string, name: string) =>
  apiFetch<{ ok: boolean }>(`/me/devices/${deviceId}/rename`, {
    method: "POST",
    body: JSON.stringify({ name }),
  });

export const deleteMyDevice = (deviceId: string) =>
  apiFetch<{ operation_id: string }>(`/me/devices/${deviceId}/delete`, { method: "POST" });

export const myDeviceVpnCredential = (deviceId: string) =>
  apiFetch<{ credential: ApiVpnCredential }>(`/me/devices/${deviceId}/vpn-credential`);

export const revealRequestPassword = (requestId: string) =>
  apiFetch<ApiOneTimeCredential>(`/me/device-requests/${requestId}/reveal-password`, {
    method: "POST",
  });

export const changeMyDeviceVpnPassword = (
  deviceId: string,
  input: { current_password: string; new_password: string; confirm_password: string },
) =>
  apiFetch<{ ok: boolean; password_status: string }>(
    `/me/devices/${deviceId}/vpn-credential/password`,
    {
      method: "POST",
      body: JSON.stringify(input),
    },
  );
export const downloadMyDeviceProfile = (deviceId: string) =>
  apiBlob("/me/devices/" + deviceId + "/profile");
