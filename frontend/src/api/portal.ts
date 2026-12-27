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
  ApiEndpointMonitorStats,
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

/** 门户操作引导：读取真实进度信号（客户端是否已下载）。 */
export const myOnboardingProgress = (signal?: AbortSignal) =>
  apiFetch<{ client_package_downloaded: boolean }>("/me/onboarding", { signal });

/** 标记引导已完成或已跳过（幂等，首次时间优先）。 */
export const completeOnboarding = () =>
  apiFetch<{ ok: boolean }>("/me/onboarding", { method: "POST" });

export const submitVerification = (realName: string) =>
  apiFetch<{ request: ApiUserVerificationRequest }>("/me/verification", {
    method: "POST",
    body: JSON.stringify({ real_name: realName }),
  });

export const myTraffic = (window = "day", signal?: AbortSignal) =>
  apiFetch<{ summary: ApiTrafficSummary }>("/me/traffic?window=" + window, { signal });
export const myCertificateRequests = (signal?: AbortSignal) =>
  apiFetch<{ items: ApiCertificateRequest[]; next_cursor?: string }>("/me/certificate-requests", {
    signal,
  });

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
export const quickCertificateRequest = () =>
  apiFetch<{ request_id: string; certificate_id: string; operation_id: string }>(
    "/me/quick-certificate-requests",
    {
      method: "POST",
    },
  );
export const renewMyCertificateAsset = (certificateId: string) =>
  apiFetch<{ operation_id: string; replayed?: boolean }>(
    `/me/certificates/${certificateId}/renew`,
    {
      method: "POST",
    },
  );
/** 查看当前用户名下证书的任务进度（用于续期后自动刷新状态）。 */
export const myCertificateOperation = (operationId: string, signal?: AbortSignal) =>
  apiFetch<{ operation: ApiOperation }>("/operations/" + operationId, { signal });
export type ApiPortalSystemSettings = {
  password_min_length: number;
  certificate_limit_per_user: number;
  temp_cert_enabled: boolean;
  temp_cert_allowed_routes: string[];
  temp_cert_validity_hours: number;
  temp_cert_limit_per_user: number;
};
export const mySystemSettings = () =>
  apiFetch<{ settings: ApiPortalSystemSettings }>("/me/system-settings");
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
export const renameMyCertificateAsset = (
  certificateId: string,
  name: string,
  deviceDescription: string,
) =>
  apiFetch<{ ok: boolean }>(`/me/certificates/${certificateId}/rename`, {
    method: "POST",
    body: JSON.stringify({ name, device_description: deviceDescription }),
  });

export const deleteMyCertificateAsset = (certificateId: string) =>
  apiFetch<{ operation_id: string }>(`/me/certificates/${certificateId}/delete`, {
    method: "POST",
  });

export const myCertificateVpnCredential = (certificateId: string) =>
  apiFetch<{ credential: ApiVpnCredential }>(`/me/certificates/${certificateId}/vpn-credential`);
export type ApiTempCertificateCredential = {
  certificate_id: string;
  vpn_username: string;
  password: string;
};
/** 临时证书的初始密码不可修改，因此可由证书所有者反复读取。 */
export const myCertificateInitialPassword = (certificateId: string) =>
  apiFetch<ApiTempCertificateCredential>(
    `/me/certificates/${certificateId}/vpn-credential/initial-password`,
  );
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

/**
 * 门户可用性监控（只读）：管理端开启监控时返回窗口统计，
 * 未开启时 stats 为 null，首页卡片据此整体隐藏。
 */
export type ApiMyEndpointMonitor = {
  enabled: boolean;
  window_days: number;
  stats: ApiEndpointMonitorStats | null;
};
export const myEndpointMonitor = (signal?: AbortSignal) =>
  apiFetch<ApiMyEndpointMonitor>("/me/endpoint-monitor", { signal });
