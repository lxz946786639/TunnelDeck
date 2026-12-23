import type { ApiError } from "./types";

export const API_BASE = (import.meta.env.VITE_API_BASE_URL || "/api/v1").replace(/\/$/, "");
let csrfToken = "";
let unauthorizedHandler: (() => void) | null = null;

export class ApiClientError extends Error {
  code: string;
  requestId?: string;
  status: number;
  details?: Record<string, unknown>;
  constructor(message: string, status: number, body?: ApiError) {
    super(message);
    this.name = "ApiClientError";
    this.status = status;
    this.code = body?.error.code || "REQUEST_FAILED";
    this.requestId = body?.error.request_id;
    this.details = body?.error.details;
  }
}

export function setCsrfToken(value: string) {
  csrfToken = value;
}
export function getCsrfToken() {
  return csrfToken;
}
export function setUnauthorizedHandler(handler: (() => void) | null) {
  unauthorizedHandler = handler;
}

type ApiFetchOptions = { suppressUnauthorizedEvent?: boolean };

function isMutating(method?: string) {
  return !["GET", "HEAD", "OPTIONS"].includes((method || "GET").toUpperCase());
}

function isMultipartBody(body: BodyInit | null | undefined) {
  return typeof FormData !== "undefined" && body instanceof FormData;
}

async function request(path: string, init: RequestInit = {}, options: ApiFetchOptions = {}) {
  const headers = new Headers(init.headers);
  if (init.body && !headers.has("Content-Type") && !isMultipartBody(init.body)) {
    headers.set("Content-Type", "application/json");
  }
  if (csrfToken && isMutating(init.method)) headers.set("X-CSRF-Token", csrfToken);
  const response = await fetch(API_BASE + path, { ...init, headers, credentials: "include" });
  if (!response.ok) {
    const text = await response.text();
    let body: ApiError | undefined;
    if (text) {
      try {
        const parsed = JSON.parse(text) as ApiError;
        if (parsed && typeof parsed === "object" && "error" in parsed) body = parsed;
      } catch {
        // Non-JSON proxy errors are still surfaced with their HTTP status.
      }
    }
    if (response.status === 401 && path !== "/auth/login" && !options.suppressUnauthorizedEvent) {
      unauthorizedHandler?.();
    }
    throw new ApiClientError(body?.error.message || "请求失败", response.status, body);
  }
  return response;
}

export async function apiFetch<T>(
  path: string,
  init: RequestInit = {},
  options: ApiFetchOptions = {},
): Promise<T> {
  const response = await request(path, init, options);
  const text = await response.text();
  let body: T | undefined;
  if (text) {
    try {
      body = JSON.parse(text) as T;
    } catch {
      body = undefined;
    }
  }
  return (body ?? (undefined as T)) as T;
}

/** Authenticated binary download with the same CSRF/401 handling as JSON requests. */
export async function apiBlob(path: string, init: RequestInit = {}): Promise<Blob> {
  const response = await request(path, init);
  return response.blob();
}
