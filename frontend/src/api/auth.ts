import { apiFetch, setCsrfToken } from "./client"
import type { ApiUser } from "./types"

export type AuthResponse = { user: ApiUser; csrf_token?: string }

export async function login(username: string, password: string) {
  const result = await apiFetch<AuthResponse>("/auth/login", { method: "POST", body: JSON.stringify({ username, password }) })
  setCsrfToken(result.csrf_token || "")
  return result
}

export async function currentUser() {
  const result = await apiFetch<{ user: ApiUser; csrf_token?: string }>("/me")
  // The backend re-issues the CSRF token on every /me so a page reload does not
  // drop the in-memory token and cause CSRF failures on later writes.
  if (result.csrf_token) setCsrfToken(result.csrf_token)
  return result.user
}

export async function logout() {
  try { await apiFetch<{ ok: boolean }>("/auth/logout", { method: "POST" }) } finally { setCsrfToken("") }
}

export async function changePassword(currentPassword: string, newPassword: string) {
  return apiFetch<{ ok: boolean }>("/me/password", { method: "POST", body: JSON.stringify({ current_password: currentPassword, new_password: newPassword }) })
}

