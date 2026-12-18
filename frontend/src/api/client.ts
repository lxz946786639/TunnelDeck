import type { ApiError } from "./types"

const API_BASE = (import.meta.env.VITE_API_BASE_URL || "/api/v1").replace(/\/$/, "")
let csrfToken = ""

export class ApiClientError extends Error {
  code: string
  requestId?: string
  status: number
  details?: Record<string, unknown>
  constructor(message: string, status: number, body?: ApiError) {
    super(message)
    this.name = "ApiClientError"
    this.status = status
    this.code = body?.error.code || "REQUEST_FAILED"
    this.requestId = body?.error.request_id
    this.details = body?.error.details
  }
}

export function setCsrfToken(value: string) { csrfToken = value }
export function getCsrfToken() { return csrfToken }

export async function apiFetch<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  if (init.body && !headers.has("Content-Type")) headers.set("Content-Type", "application/json")
  if (csrfToken && init.method && !["GET", "HEAD", "OPTIONS"].includes(init.method.toUpperCase())) headers.set("X-CSRF-Token", csrfToken)
  const response = await fetch(API_BASE + path, { ...init, headers, credentials: "include" })
  const text = await response.text()
  let body: T | ApiError | undefined
  if (text) {
    try { body = JSON.parse(text) as T | ApiError } catch { body = undefined }
  }
  if (!response.ok) {
    const errorBody = body && typeof body === "object" && "error" in body ? body as ApiError : undefined
    throw new ApiClientError(errorBody?.error.message || "请求失败", response.status, errorBody)
  }
  return (body ?? (undefined as T)) as T
}

