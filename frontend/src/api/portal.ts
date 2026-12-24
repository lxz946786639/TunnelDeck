import { apiBlob, apiFetch } from "./client";
import type {
  ApiCertificateAsset,
  ApiSession,
  ApiUser,
  ApiTrafficSummary,
  ApiCertificateRequest,
  ApiVpnCredential,
  ApiOneTimeCredential,
  ApiAuditEvent,
  ApiOperation,
  ApiCertificateTimeline,
  ApiUserVerificationRequest,
  ApiPoolAvailable,
} from "./types";

export const myCertificateAssets = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiCertificateAsset[]; next_cursor?: string }>("/me/certificates", { signal });
/** 地址池当前可分配的固定 IP 列表（与管理员端同一计算口径）。 */
export const getPoolAvailable = () => apiFetch<ApiPoolAvailable>("/me/pool/available");
export const mySessions = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiSession[]; next_cursor?: string }>("/me/sessions", { signal });

export const updateMyProfile = (input: { display_name: string }) =>
  apiFetch<{ ok: boolean; user: ApiUser }>("/me/profile", {
    method: "PATCH",
    body: JSON.stringify(input),
  });
export const myVerificationRequest = (signal?: AbortSignal) =>
  apiFetch<{ request: ApiUserVerificationRequest | null }>("/me/verification", { signal });

export const submitVerification = (realName: string) =>
  apiFetch<{ request: ApiUserVerificationRequest }>("/me/verification", {
    method: "POST",
    body: JSON.stringify({ real_name: realName }),
  });

export const myTraffic = (window = "day", signal?: AbortSignal) =>
  apiFetch<{ summary: ApiTrafficSummary }>("/me/traffic?window=" + window, { signal });
export const myCertificateRequests = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiCertificateRequest[]; next_cursor?: string }>("/me/certificate-requests", { signal });

// 申请详情 + 处理记录：安全字段子集、审计轨迹与签发任务时间线。
export type ApiCertificateRequestDetail = {
  request: Omit<
    ApiCertificateRequest,
    "policy" | "credential_delivery_ready" | "reviewed_by" | "user_id"
  >;
  audits: ApiAuditEvent[];
  operations: ApiOperation[];
};
export const myCertificateRequestDetail = (requestId: string) =>
  apiFetch<ApiCertificateRequestDetail>("/me/certificate-requests/" + requestId);

export type SubmitCertificateRequestInput = {
  kind: string;
  certificate_id?: string;
  certificate_name: string;
  platform?: string;
  reason?: string;
  validity_days: number;
  vpn_credential_mode: "auto" | "manual";
  vpn_password?: string;
  fixed_ip?: string;
  requested_fixed_ip?: string;
  requested_route_cidrs?: string[];
};
export const submitCertificateRequest = (input: SubmitCertificateRequestInput) =>
  apiFetch<{ request: ApiCertificateRequest }>("/me/certificate-requests", {
    method: "POST",
    body: JSON.stringify(input),
  });
export type ApiCertificateAssetCertificate = {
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
export const myCertificateAssetCertificates = (certificateId: string) =>
  apiFetch<{ items: ApiCertificateAssetCertificate[]; next_cursor?: string }>(
    "/me/certificates/" + certificateId + "/certificates",
  );
export const renameMyCertificateAsset = (certificateId: string, name: string, deviceDescription: string) =>
  apiFetch<{ ok: boolean }>(`/me/certificates/${certificateId}/rename`, {
    method: "POST",
    body: JSON.stringify({ name, device_description: deviceDescription }),
  });

export const deleteMyCertificateAsset = (certificateId: string) =>
  apiFetch<{ operation_id: string }>(`/me/certificates/${certificateId}/delete`, { method: "POST" });

export const myCertificateVpnCredential = (certificateId: string) =>
  apiFetch<{ credential: ApiVpnCredential }>(`/me/certificates/${certificateId}/vpn-credential`);
export const myCertificateAssetTimeline = (certificateId: string, signal?: AbortSignal) =>
  apiFetch<ApiCertificateTimeline>(`/me/certificates/${certificateId}/timeline`, { signal });

export const revealRequestPassword = (requestId: string) =>
  apiFetch<ApiOneTimeCredential>(`/me/certificate-requests/${requestId}/reveal-password`, {
    method: "POST",
  });

export const changeMyCertificateAssetVpnPassword = (
  certificateId: string,
  input: { current_password: string; new_password: string; confirm_password: string },
) =>
  apiFetch<{ ok: boolean; password_status: string }>(
    `/me/certificates/${certificateId}/vpn-credential/password`,
    {
      method: "POST",
      body: JSON.stringify(input),
    },
  );
export const downloadMyCertificateAssetProfile = (certificateId: string) =>
  apiBlob("/me/certificates/" + certificateId + "/profile");
