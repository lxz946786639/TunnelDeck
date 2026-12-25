import { useState, type FormEvent } from "react";
import { LockKeyhole, UserRound } from "lucide-react";
import { Button, Field, Input, PasswordInput } from "../ds/primitives";
import { Banner } from "../ds/feedback";
import { Link, useRouter } from "../lib/router";
import { register } from "../api/auth";
import { ApiClientError } from "../api/client";
import AuthFrame from "./AuthFrame";
import { CaptchaField, useCaptcha } from "./CaptchaField";

const usernamePattern = /^[A-Za-z][A-Za-z0-9._-]{1,31}$/;

export default function RegisterPage() {
  const { navigate } = useRouter();
  const [name, setName] = useState("");
  const [pwd, setPwd] = useState("");
  const [confirm, setConfirm] = useState("");
  const [captchaText, setCaptchaText] = useState("");
  const [errors, setErrors] = useState<{ name?: string; pwd?: string; confirm?: string; captcha?: string; form?: string }>({});
  const [busy, setBusy] = useState(false);
  const captchaState = useCaptcha();

  const refreshCaptcha = () => {
    setCaptchaText("");
    void captchaState.refresh();
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const next: typeof errors = {};
    if (!usernamePattern.test(name.trim())) next.name = "用户名需以字母开头，长度 2–32 位，仅可包含字母、数字、点、下划线和短横线";
    if (pwd.length < 6) next.pwd = "密码长度至少 6 位";
    if (!confirm) next.confirm = "请再次输入密码";
    else if (confirm !== pwd) next.confirm = "两次输入的密码不一致";
    if (!captchaText.trim()) next.captcha = "请输入验证码";
    if (!captchaState.captcha) next.captcha = captchaState.error || "验证码尚未加载";
    if (Object.keys(next).length) {
      setErrors(next);
      return;
    }
    setBusy(true);
    setErrors({});
    try {
      await register(name.trim(), pwd, captchaState.captcha!.captcha_id, captchaText.trim());
      // Carry the new account back to the login page so it can confirm the
      // registration and guide the user straight into logging in.
      navigate("/login?registered=1&u=" + encodeURIComponent(name.trim()));
    } catch (cause) {
      setErrors({ form: cause instanceof ApiClientError ? cause.message : "注册失败，请稍后重试" });
      refreshCaptcha();
    } finally {
      setBusy(false);
    }
  };

  return (
    <AuthFrame tools={<span />} title="用户注册" description="注册后默认为未认证的临时普通用户">
      {errors.form && <Banner tone="bad" className="mb-4">{errors.form}</Banner>}
      <form onSubmit={submit} autoComplete="off" noValidate>
        <Field label="用户名" htmlFor="register-login" error={errors.name}>
          <div className="relative">
            <UserRound className="pointer-events-none absolute top-3.5 left-3.5 text-slate-400" size={18} />
            <Input
              id="register-login"
              className="!pl-10"
              placeholder="请输入用户名"
              value={name}
              maxLength={32}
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
          <Field label="密码" htmlFor="register-pwd" error={errors.pwd} hint="至少 6 位">
            <div className="relative">
              <PasswordInput
                id="register-pwd"
                className="!pl-10"
                autoComplete="new-password"
                placeholder="请设置登录密码"
                disabled={busy}
                value={pwd}
                invalid={!!errors.pwd}
                onChange={(event) => {
                  setPwd(event.target.value);
                  setErrors({});
                }}
              />
              <LockKeyhole className="pointer-events-none absolute top-3.5 left-3.5 text-slate-400" size={18} />
            </div>
          </Field>
        </div>
        <div className="mt-5">
          <Field label="确认密码" htmlFor="register-confirm" error={errors.confirm}>
            <div className="relative">
              <PasswordInput
                id="register-confirm"
                className="!pl-10"
                autoComplete="new-password"
                placeholder="请再次输入密码"
                disabled={busy}
                value={confirm}
                invalid={!!errors.confirm}
                onChange={(event) => {
                  setConfirm(event.target.value);
                  setErrors({});
                }}
              />
              <LockKeyhole className="pointer-events-none absolute top-3.5 left-3.5 text-slate-400" size={18} />
            </div>
          </Field>
        </div>
        <div className="mt-5">
          <CaptchaField
            id="register-captcha"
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
          {busy ? "注册中…" : "注册账号"}
        </Button>
      </form>
      <p className="mt-6 border-t border-line pt-5 text-center text-sm text-slate-500">
        已有账号？<Link to="/login" className="font-medium text-brand hover:underline">返回登录</Link>
      </p>
    </AuthFrame>
  );
}
