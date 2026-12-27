import { API_BASE, apiBlob, apiFetch } from "../api/client";
import type { Session } from "../state/session";
import type { ApiClientPackage } from "../api/types";

export type Draft = {
  kind: string;
  certificateId?: string;
  certificateName: string;
  platform: string;
  reason: string;
};

export function accountTypeLabel(accountType: Session["accountType"]) {
  return accountType === "temp" ? "临时账号" : "长期账号";
}

export function myProfile(session: Session) {
  return {
    login: session.login,
    displayName: session.displayName,
    accountType: session.accountType,
    source: session.source,
    verified: session.verified,
    realName: session.realName,
    expiresAt: session.validUntil,
    status: session.mustChangePassword ? ("first_login" as const) : ("active" as const),
  };
}

export function unavailable(
  session: Session,
  certificate: {
    certificate_type?: string;
    config_ready: boolean;
    certStatus: string;
    unissued: boolean;
    failed: boolean;
    issuing?: boolean;
    notAfter?: string;
  },
) {
  const temp = certificate.certificate_type === "temp";
  if (certificate.certStatus === "revoked")
    return temp ? "临时证书已吊销，请删除后重新申请" : "证书已吊销，请重新申请";
  if (certificate.certStatus === "disabled")
    return temp ? "临时证书已停用，请删除后重新申请" : "证书已停用，请重新申请";
  if (certificate.certStatus === "rejected") return "证书申请已被拒绝，该证书不可使用";
  if (certificate.failed)
    return temp ? "临时证书签发失败，可删除后重新申请" : "证书状态异常，配置不可用，请联系管理员";
  if (certificate.certStatus === "issuing" || certificate.issuing)
    return "证书签发中，请稍后刷新查看";
  if (certificate.unissued || certificate.certStatus === "pending") return "尚未完成证书签发";
  if (
    certificate.certStatus === "expired" ||
    (certificate.notAfter && Date.parse(certificate.notAfter) <= Date.now())
  ) {
    return temp ? "临时证书过期后无法连接，请及时关注并续期。" : "证书已过期，请申请重签";
  }
  if (!certificate.config_ready) return "配置尚未就绪";
  if (!session.displayName) return "账号或会话已失效";
  return "";
}

export async function clientDownloads(): Promise<ApiClientPackage[]> {
  const result = await apiFetch<{ items: ApiClientPackage[]; next_cursor?: string }>(
    "/client-packages?state=published",
  );
  return result.items;
}

/**
 * Direct download URL for a client package. Large installers (100+ MB) must
 * not be buffered into a Blob first: the browser silently cancels or stalls
 * such downloads. Navigating to this URL lets the browser download manager
 * stream the file to disk; the protected endpoint authenticates via the
 * session cookie, so no CSRF header is required for GET.
 */
export const clientPackageDownloadUrl = (packageId: string) =>
  `${API_BASE}/client-packages/${packageId}/download`;

/** Blob-based download, kept for small payloads. Prefer clientPackageDownloadUrl for installers. */
export const downloadClientPackage = (packageId: string) =>
  apiBlob(`/client-packages/${packageId}/download`);
