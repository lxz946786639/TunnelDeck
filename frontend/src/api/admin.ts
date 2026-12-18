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
