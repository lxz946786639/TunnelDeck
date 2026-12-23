export function legacyAdminRedirect(fullPath: string): string | null {
  const [path, query = ""] = fullPath.split("?");
  if (path !== "/admin/user-verifications") return null;
  const request = new URLSearchParams(query).get("request");
  const params = new URLSearchParams({ tab: "verifications" });
  if (request) params.set("request", request);
  return "/admin/users?" + params.toString();
}
