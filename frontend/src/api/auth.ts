import { apiFetch, setCsrfToken } from "./client";
import type { ApiUser } from "./types";

export type AuthResponse = { user: ApiUser; csrf_token?: string };

export async function login(
  username: string,
  password: string,
  captchaId: string,
  captchaText: string,
) {
  const result = await apiFetch<AuthResponse>("/auth/login", {
    method: "POST",
    body: JSON.stringify({ username, password, captcha_id: captchaId, captcha_text: captchaText }),
  });
  setCsrfToken(result.csrf_token || "");
  return result;
}

export const fetchCaptcha = (signal?: AbortSignal) =>
  apiFetch<import("./types").ApiCaptcha>(
    "/auth/captcha",
    { signal },
    { suppressUnauthorizedEvent: true },
  );

// 是否开放用户注册（系统管理 → 全局策略）。登录/注册页据此决定是否展示注册入口。
export const fetchRegistrationStatus = (signal?: AbortSignal) =>
  apiFetch<{ enabled: boolean }>(
    "/auth/registration-status",
    { signal },
    { suppressUnauthorizedEvent: true },
  );

export const register = (
  username: string,
  password: string,
  captchaId: string,
  captchaText: string,
) =>
  apiFetch<{ user: import("./types").ApiUser }>("/auth/register", {
    method: "POST",
    body: JSON.stringify({ username, password, captcha_id: captchaId, captcha_text: captchaText }),
  });

export async function currentUser(signal?: AbortSignal) {
  const result = await apiFetch<{ user: ApiUser; csrf_token?: string }>(
    "/me",
    { signal },
    { suppressUnauthorizedEvent: true },
  );
  // The backend re-issues the CSRF token on every /me so a page reload does not
  // drop the in-memory token and cause CSRF failures on later writes.
  if (result.csrf_token) setCsrfToken(result.csrf_token);
  return result.user;
}

export async function logout() {
  try {
    await apiFetch<{ ok: boolean }>(
      "/auth/logout",
      { method: "POST" },
      { suppressUnauthorizedEvent: true },
    );
  } finally {
    setCsrfToken("");
  }
}

export async function changePassword(currentPassword: string, newPassword: string) {
  // The backend rotates the session on success and returns the new CSRF token;
  // update the in-memory token so subsequent writes keep working without a
  // page reload or re-login.
  const result = await apiFetch<{ ok: boolean; csrf_token?: string }>("/me/password", {
    method: "POST",
    body: JSON.stringify({ current_password: currentPassword, new_password: newPassword }),
  });
  if (result.csrf_token) setCsrfToken(result.csrf_token);
  return result;
}
