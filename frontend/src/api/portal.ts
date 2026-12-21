import { apiFetch } from "./client"
import type { ApiDevice, ApiSession, ApiTrafficSummary, ApiDeviceRequest, ApiVpnCredential, ApiOneTimeCredential } from "./types"

export const myDevices = () => apiFetch<{ items: ApiDevice[]; next_cursor?: string }>("/me/devices")
export const mySessions = () => apiFetch<{ items: ApiSession[]; next_cursor?: string }>("/me/sessions")
export const myTraffic = (window = "day") => apiFetch<{ summary: ApiTrafficSummary }>("/me/traffic?window=" + window)
export const myDeviceRequests = () => apiFetch<{ items: ApiDeviceRequest[]; next_cursor?: string }>("/me/device-requests")

export type SubmitDeviceRequestInput = {
  kind: string
  device_id?: string
  device_name: string
  platform?: string
  reason?: string
  validity_days: number
  vpn_credential_mode: "auto" | "manual"
  vpn_password?: string
  fixed_ip?: string
  requested_fixed_ip?: string
  requested_route_cidrs?: string[]
}
export const submitDeviceRequest = (input: SubmitDeviceRequestInput) =>
  apiFetch<{ request: ApiDeviceRequest }>("/me/device-requests", { method: "POST", body: JSON.stringify(input) })
export type ApiDeviceCertificate = {
  id: string
  common_name: string
  serial: string
  fingerprint: string
  state: string
  not_before?: string
  not_after?: string
  issued_at: string
  revoked_at?: string
  config_ready: boolean
}
export const myDeviceCertificates = (deviceId: string) =>
  apiFetch<{ items: ApiDeviceCertificate[]; next_cursor?: string }>("/me/devices/" + deviceId + "/certificates")
export const renameMyDevice = (deviceId: string, name: string) =>
  apiFetch<{ ok: boolean }>(`/me/devices/${deviceId}/rename`, { method: "POST", body: JSON.stringify({ name }) })


export const myDeviceVpnCredential = (deviceId: string) =>
  apiFetch<{ credential: ApiVpnCredential }>(`/me/devices/${deviceId}/vpn-credential`)

export const revealRequestPassword = (requestId: string) =>
  apiFetch<ApiOneTimeCredential>(`/me/device-requests/${requestId}/reveal-password`, { method: "POST" })

export const changeMyDeviceVpnPassword = (
  deviceId: string,
  input: { current_password: string; new_password: string; confirm_password: string },
) =>
  apiFetch<{ ok: boolean; password_status: string }>(`/me/devices/${deviceId}/vpn-credential/password`, {
    method: "POST",
    body: JSON.stringify(input),
  })
const fileURL = async (path: string, fallbackMessage: string): Promise<Blob> => {
  const response = await fetch(path, { credentials: "include" })
  if (!response.ok) throw new Error((await response.text()) || fallbackMessage)
  return response.blob()
}
export const downloadMyDeviceProfile = (deviceId: string) => fileURL("/api/v1/me/devices/" + deviceId + "/profile", "下载失败")
