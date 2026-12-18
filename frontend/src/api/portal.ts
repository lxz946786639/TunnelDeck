import { apiFetch } from "./client"
import type { ApiDevice } from "./types"

export const myDevices = () => apiFetch<{ items: ApiDevice[]; next_cursor?: string }>("/me/devices")


import type { ApiSession, ApiTrafficSummary, ApiDeviceRequest } from "./types"

export const mySessions = () => apiFetch<{ items: ApiSession[]; next_cursor?: string }>("/me/sessions")
export const myTraffic = (window = "day") => apiFetch<{ summary: ApiTrafficSummary }>("/me/traffic?window=" + window)
export const myDeviceRequests = () => apiFetch<{ items: ApiDeviceRequest[]; next_cursor?: string }>("/me/device-requests")
export const submitDeviceRequest = (input: { kind: string; device_id?: string; device_name: string; platform?: string; reason?: string }) => apiFetch<{ request: ApiDeviceRequest }>("/me/device-requests", { method: "POST", body: JSON.stringify(input) })
export const downloadMyDeviceProfile = async (deviceId: string): Promise<Blob> => {
  const response = await fetch("/api/v1/me/devices/" + deviceId + "/profile", { credentials: "include" })
  if (!response.ok) throw new Error("下载失败")
  return response.blob()
}
