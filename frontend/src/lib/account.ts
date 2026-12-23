export type AccountSource = "registration" | "manual";

export function accountSourceLabel(source: AccountSource): "注册" | "系统" {
  return source === "registration" ? "注册" : "系统";
}
