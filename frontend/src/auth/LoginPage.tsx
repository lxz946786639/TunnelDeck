import { useEffect, useState, type FormEvent } from "react";
import { CircleHelp, LifeBuoy, LockKeyhole, UserRound } from "lucide-react";
import { Button, Field, Input, PasswordInput } from "../ds/primitives";
import { Banner } from "../ds/feedback";
import { Link, useRouter } from "../lib/router";
import { useSession } from "../state/session";
import { fetchRegistrationStatus } from "../api/auth";
import AuthFrame from "./AuthFrame";
import { CaptchaField, useCaptcha } from "./CaptchaField";

export default function LoginPage() {
  const { login } = useSession();
  const { path: location } = useRouter();
  // Set by RegisterPage after a successful sign-up (`#/login?registered=1&u=<name>`):
  // confirm the registration and pre-fill the account to guide the login.
  const loginQuery = new URLSearchParams(location.split("?")[1] || "");
  const registeredNotice = loginQuery.get("registered") === "1";
  const registeredName = loginQuery.get("u") || "";
  const [name, setName] = useState(registeredName);
  const [pwd, setPwd] = useState("");
  const [captchaText, setCaptchaText] = useState("");
  const [errors, setErrors] = useState<{
    name?: string;
    pwd?: string;
    captcha?: string;
    form?: string;
  }>({});
  const [busy, setBusy] = useState(false);
  const captchaState = useCaptcha();
  // 注册入口由管理员在全局策略中控制；默认隐藏，开启后才展示。
  const [registrationOpen, setRegistrationOpen] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    fetchRegistrationStatus(controller.signal)
      .then((res) => setRegistrationOpen(res.enabled))
      .catch(() => setRegistrationOpen(false));
    return () => controller.abort();
  }, []);

  const refreshCaptcha = () => {
    setCaptchaText("");
    void captchaState.refresh();
  };

  useEffect(() => {
    if (registeredNotice) document.getElementById("pwd")?.focus();
  }, [registeredNotice]);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const next: typeof errors = {};
    if (!name.trim()) next.name = "请输入用户名";
    if (!pwd.trim()) next.pwd = "请输入密码";
    if (!captchaText.trim()) next.captcha = "请输入验证码";
    if (!captchaState.captcha) next.captcha = captchaState.error || "验证码尚未加载";
    if (Object.keys(next).length) {
      setErrors(next);
      return;
    }
    setBusy(true);
    setErrors({});
    const result = await login(name, pwd, captchaState.captcha!.captcha_id, captchaText.trim());
    setBusy(false);
    setPwd("");
    if (!result.ok) {
      setErrors({ form: result.error });
      refreshCaptcha();
    }
  };

  return (
    <AuthFrame
      tools={
        <Link
          to="/help"
          className="flex items-center gap-1.5 text-sm font-medium text-ink-2 hover:text-brand"
        >
          <LifeBuoy size={16} />
          客户端与帮助
        </Link>
      }
      title="账号登录"
      description="使用 TunnelDeck 本地账号登录"
    >
      {registeredNotice && (
        <Banner tone="ok" className="mb-4">
          注册成功！
          {registeredName ? `请使用账号「${registeredName}」登录。` : "请使用新账号登录。"}
        </Banner>
      )}
      {errors.form && (
        <Banner tone="bad" className="mb-4">
          {errors.form}
        </Banner>
      )}
      <form onSubmit={submit} autoComplete="off" noValidate>
        <Field label="用户名" htmlFor="login" error={errors.name}>
          <div className="relative">
            <UserRound
              className="pointer-events-none absolute top-3.5 left-3.5 text-ink-3"
              size={18}
            />
            <Input
              id="login"
              className="!pl-10"
              placeholder="请输入用户名"
              value={name}
              disabled={busy}
              invalid={!!errors.name}
              onChange={(event) => {
                setName(event.target.value);
                setErrors({});
              }}
            />
          </div>
        </Field>
        <div className="mt-5">
          <Field label="密码" htmlFor="pwd" error={errors.pwd}>
            <div className="relative">
              <PasswordInput
                id="pwd"
                className="!pl-10"
                autoComplete="current-password"
                placeholder="请输入密码"
                disabled={busy}
                value={pwd}
                invalid={!!errors.pwd}
                onChange={(event) => {
                  setPwd(event.target.value);
                  setErrors({});
                }}
              />
              <LockKeyhole
                className="pointer-events-none absolute top-3.5 left-3.5 text-ink-3"
                size={18}
              />
            </div>
          </Field>
        </div>
        <div className="mt-5">
          <CaptchaField
            id="login-captcha"
            captcha={captchaState.captcha}
            loading={captchaState.loading}
            error={errors.captcha || captchaState.error}
            text={captchaText}
            onTextChange={(value) => {
              setCaptchaText(value);
              setErrors({});
            }}
            onRefresh={refreshCaptcha}
            disabled={busy}
          />
        </div>
        <Button type="submit" variant="primary" className="mt-7 w-full shadow-sm" loading={busy}>
          {busy ? "登录中…" : "登录"}
        </Button>
      </form>
      <div className="mt-6 flex items-center justify-between border-t border-line pt-5 text-sm">
        <span className="flex items-center gap-1.5 text-ink-3">
          <CircleHelp size={15} />
          无法登录？请联系管理员
        </span>
        {registrationOpen && (
          <Link to="/register" className="font-medium text-brand hover:underline">
            注册账号
          </Link>
        )}
      </div>
    </AuthFrame>
  );
}
