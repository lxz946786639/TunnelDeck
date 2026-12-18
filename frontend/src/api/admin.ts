import { apiFetch } from "./client"
import type { ApiAuditEvent, ApiDevice, ApiOperation, ApiUser } from "./types"

export const listUsers = () => apiFetch<{ items: ApiUser[]; next_cursor?: string }>("/users")
export const listDevices = () => apiFetch<{ items: ApiDevice[]; next_cursor?: string }>("/devices")
export const listAuditEvents = () => apiFetch<{ items: ApiAuditEvent[]; next_cursor?: string }>("/audit-events")
export const listOperations = () => apiFetch<{ items: ApiOperation[]; next_cursor?: string }>("/operations")
export const getOperation = (id: string) => apiFetch<{ operation: ApiOperation }>("/operations/" + id)

export type CreateUserInput = {
  username: string
  display_name?: string
  password: string
  role?: "admin" | "user"
  temporary?: boolean
  valid_until?: string | null
  note?: string
}

export type UpdateUserInput = {
  display_name?: string
  role?: "admin" | "user"
  valid_until?: string | null
  note?: string
}

export const createUser = (input: CreateUserInput) =>
  apiFetch<{ user: ApiUser }>("/users", { method: "POST", body: JSON.stringify(input) })

export const updateUser = (id: string, input: UpdateUserInput) =>
  apiFetch<{ user: ApiUser }>(`/users/${id}`, { method: "PUT", body: JSON.stringify(input) })

export const disableUser = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/users/${id}/disable`, { method: "POST" })

export const restoreUser = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/users/${id}/restore`, { method: "POST" })

export const resetUserPassword = (id: string, password: string) =>
  apiFetch<{ ok: boolean }>(`/users/${id}/password-reset`, { method: "POST", body: JSON.stringify({ password }) })

export type CreateDeviceInput = {
  user_id?: string | null
  name: string
  platform?: string
  note?: string
}

export const createDevice = (input: CreateDeviceInput) =>
  apiFetch<{ device: ApiDevice }>("/devices", { method: "POST", body: JSON.stringify(input) })

export const disableDevice = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/devices/${id}/disable`, { method: "POST" })

export const restoreDevice = (id: string) =>
  apiFetch<{ ok: boolean; state: string }>(`/devices/${id}/restore`, { method: "POST" })

export type CreateOperationInput = {
  type: string
  target_type: string
  target_id?: string | null
  input?: Record<string, unknown>
}

export const createOperation = (input: CreateOperationInput, idempotencyKey?: string) =>
  apiFetch<{ operation_id: string; operation: ApiOperation; replayed?: boolean }>("/operations", {
    method: "POST",
    body: JSON.stringify(input),
    headers: idempotencyKey ? { "Idempotency-Key": idempotencyKey } : undefined,
  })

export function watchOperation(id: string, onUpdate: (operation: ApiOperation) => void, onError?: (error: unknown) => void) {
  let stopped = false
  let timer: ReturnType<typeof setTimeout> | undefined
  const poll = async () => {
    try {
      const result = await getOperation(id)
      if (stopped) return
      onUpdate(result.operation)
      if (!["succeeded", "failed", "rolled_back", "partially_failed", "manual_recovery_required", "cancelled"].includes(result.operation.state)) timer = setTimeout(poll, 1500)
    } catch (error) {
      if (!stopped) { onError?.(error); timer = setTimeout(poll, 3000) }
    }
  }
  void poll()
  return () => { stopped = true; if (timer) clearTimeout(timer) }
}

import type { ApiSession, ApiTrafficSummary, ApiAlert, ApiBackupRecord, ApiNetworkDefaults, ApiPoolUsage, ApiPolicyRevision, ApiClientPackage } from "./types"

export const listSessions = () => apiFetch<{ items: ApiSession[]; next_cursor?: string }>("/sessions/active")
export const listSessionHistory = () => apiFetch<{ items: ApiSession[]; next_cursor?: string }>("/sessions")
export const trafficSummary = (window = "day") => apiFetch<{ summary: ApiTrafficSummary }>("/traffic/summary?window=" + window)
export const listAlerts = (state = "") => apiFetch<{ items: ApiAlert[]; next_cursor?: string }>("/alerts" + (state ? "?state=" + state : ""))
export const ackAlert = (id: string) => apiFetch<{ ok: boolean }>(`/alerts/${id}/ack`, { method: "POST" })
export const resolveAlert = (id: string, note = "") => apiFetch<{ ok: boolean }>(`/alerts/${id}/resolve`, { method: "POST", body: JSON.stringify({ note }) })
export const listBackups = () => apiFetch<{ items: ApiBackupRecord[]; next_cursor?: string }>("/backups")
export const getNetworkDefaults = () => apiFetch<{ defaults: ApiNetworkDefaults }>("/network/defaults")
export const saveNetworkDefaults = (defaults: ApiNetworkDefaults) => apiFetch<{ ok: boolean }>("/network/defaults", { method: "POST", body: JSON.stringify(defaults) })
export const getPoolUsage = () => apiFetch<{ pool: ApiPoolUsage }>("/network/pool")
export const getDeviceRoutingPolicy = (id: string) => apiFetch<{ device_id: string; active_policy?: ApiPolicyRevision; revisions?: ApiPolicyRevision[] }>(`/devices/${id}/routing-policy`)
export const previewRoutingPolicy = (id: string, policy: Record<string, unknown>) => apiFetch<{ policy: Record<string, unknown>; conflicts?: unknown[] }>(`/devices/${id}/routing-policy/preview`, { method: "POST", body: JSON.stringify(policy) })
export const applyRoutingPolicy = (id: string, policy: Record<string, unknown>) => apiFetch<{ operation_id: string; operation: ApiOperation; revision?: ApiPolicyRevision }>(`/devices/${id}/routing-policy`, { method: "POST", body: JSON.stringify(policy) })
export const getDeviceIPAllocation = (id: string) => apiFetch<{ device_id: string; allocated: boolean; address?: string }>(`/devices/${id}/ip-allocation`)
export const disconnectSession = (id: string) => apiFetch<{ operation_id: string; operation: ApiOperation }>(`/sessions/${id}/disconnect`, { method: "POST" })
export const listClientPackages = (state = "") => apiFetch<{ items: ApiClientPackage[]; next_cursor?: string }>("/client-packages" + (state ? "?state=" + state : ""))
export const createClientPackage = (input: Record<string, unknown>) => apiFetch<{ package: ApiClientPackage }>("/client-packages/upload", { method: "POST", body: JSON.stringify(input) })
export const publishClientPackage = (id: string) => apiFetch<{ ok: boolean }>(`/client-packages/${id}/publish`, { method: "POST" })
export const withdrawClientPackage = (id: string) => apiFetch<{ ok: boolean }>(`/client-packages/${id}/withdraw`, { method: "POST" })
