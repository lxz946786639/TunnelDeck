import { apiBlob, apiFetch } from "../api/client";
import type { Session } from "../state/session";
import type { ApiClientPackage } from "../api/types";

export type Draft = {
  kind: string;
  deviceId?: string;
  deviceName: string;
  platform: string;
  reason: string;
};

export function myProfile(session: Session) {
  return {
    login: session.login,
    displayName: session.displayName,
    accountType: session.accountType,
    expiresAt: session.validUntil,
    status: session.mustChangePassword ? ("first_login" as const) : ("active" as const),
  };
}

export function unavailable(
  session: Session,
  device: {
    config_ready: boolean;
    certStatus: string;
    unissued: boolean;
    failed: boolean;
    issuing?: boolean;
    notAfter?: string;
  },
) {
  if (device.certStatus === "revoked") return "设备已停用，证书已吊销，请联系管理员处理";
  if (device.certStatus === "disabled") return "设备已停用，如需恢复请联系管理员";
  if (device.certStatus === "rejected") return "设备申请已被拒绝，该设备不可使用";
  if (device.failed) return "设备状态异常，配置不可用，请联系管理员";
  if (device.certStatus === "issuing" || device.issuing) return "证书签发中，请稍后刷新查看";
  if (device.unissued || device.certStatus === "pending") return "尚未完成证书签发";
  if (
    device.certStatus === "expired" ||
    (device.notAfter && Date.parse(device.notAfter) <= Date.now())
  ) {
    return "证书已过期，请申请重签";
  }
  if (!device.config_ready) return "配置尚未就绪";
  if (!session.displayName) return "账号或会话已失效";
  return "";
}

export async function clientDownloads(): Promise<ApiClientPackage[]> {
  const result = await apiFetch<{ items: ApiClientPackage[]; next_cursor?: string }>(
    "/client-packages?state=published",
  );
  return result.items;
}

export const downloadClientPackage = (packageId: string) => apiBlob(`/client-packages/${packageId}/download`);
