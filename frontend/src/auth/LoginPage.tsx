import { useEffect, useState, type FormEvent } from "react";
import { ChevronDown, CircleHelp, FlaskConical, LockKeyhole, UserRound } from "lucide-react";
import { Button, Field, Input, PasswordInput } from "../ds/primitives";
import { Banner } from "../ds/feedback";
import { Modal } from "../ds/overlay";
import { DemoBadge } from "../ds/status";
import { useSession } from "../state/session";
import AuthFrame from "./AuthFrame";

const demos = [
  ["zhang.admin", "管理员", "管理控制台"],
  ["li.wei", "普通用户", "我的 VPN"],
  ["chen.xin", "首次登录", "强制改密"],
  ["zhao.lin", "已停用", "统一错误提示"],
  ["sun.qi", "已到期", "统一错误提示"],
];

export default function LoginPage({ review = false }: { review?: boolean }) {
  const { login } = useSession();
  const [show, setShow] = useState(review);
  const [name, setName] = useState("");
  const [pwd, setPwd] = useState("");
  const [errors, setErrors] = useState<{ name?: string; pwd?: string; form?: string }>({});
  const [attempts, setAttempts] = useState(0);
  const [remaining, setRemaining] = useState(0);
  const [busy, setBusy] = useState(false);
  const disabled = busy || remaining > 0;
  useEffect(() => {
    if (!remaining) return;
    const timer = setTimeout(() => setRemaining(remaining - 1), 1000);
    return () => clearTimeout(timer);
  }, [remaining]);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (disabled) return;
    if (!name.trim() || !pwd.trim())
      return setErrors({
        name: name.trim() ? undefined : "请输入用户名",
        pwd: pwd.trim() ? undefined : "请输入密码",
      });
    setBusy(true);
    setErrors({});
    setTimeout(async () => {
      const result = await login(name, pwd);
      setBusy(false);
      setPwd("");
      if (result.ok) return;
      if (attempts >= 2) {
        setRemaining(15);
        setAttempts(0);
      } else {
        setAttempts(attempts + 1);
        setErrors({ form: result.error });
      }
    }, 450);
  };
  return (
    <AuthFrame
      title="账号登录"
      description="仅限演示账号，请勿输入真实密码"
      tools={
        <Button
          className="!h-9 !rounded-lg !border-slate-200 !text-slate-600"
          icon={<FlaskConical size={16} />}
          onClick={() => setShow(true)}
        >
          原型评审
          <ChevronDown size={14} />
        </Button>
      }
    >
      {remaining > 0 ? (
        <Banner tone="warn" className="mb-4">
          尝试次数过多，登录已暂时锁定。请在 {remaining} 秒后重试。
        </Banner>
      ) : (
        errors.form && (
          <Banner tone="bad" className="mb-4">
            {errors.form}
          </Banner>
        )
      )}
      <form onSubmit={submit} autoComplete="off" noValidate>
        <Field label="用户名" htmlFor="login" error={errors.name}>
          <div className="relative">
            <UserRound
              className="pointer-events-none absolute top-3.5 left-3.5 text-slate-400"
              size={18}
            />
            <Input
              id="login"
              className="!pl-10"
              placeholder="请输入用户名"
              value={name}
              disabled={disabled}
              invalid={!!errors.name}
              onChange={(e) => {
                setName(e.target.value);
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
                autoComplete="off"
                placeholder="请输入密码"
                disabled={disabled}
                value={pwd}
                invalid={!!errors.pwd}
                onChange={(e) => {
                  setPwd(e.target.value);
                  setErrors({});
                }}
              />
              <LockKeyhole
                className="pointer-events-none absolute top-3.5 left-3.5 text-slate-400"
                size={18}
              />
            </div>
          </Field>
        </div>
        <Button
          type="submit"
          variant="primary"
          className="mt-7 w-full shadow-sm"
          loading={busy}
          disabled={disabled}
        >
          {busy ? "登录中…" : remaining ? `已锁定（${remaining} 秒）` : "登录"}
        </Button>
      </form>
      <p className="mt-6 flex items-center justify-center gap-1.5 border-t border-line pt-5 text-sm text-slate-500">
        <CircleHelp size={15} />
        无法登录？请联系系统管理员
      </p>
      <Modal
        open={show}
        onClose={() => setShow(false)}
        title="原型评审 · 演示数据"
        desc="仅用于本地演示，不连接真实服务。"
        footer={
          <Button variant="primary" onClick={() => setShow(false)}>
            返回登录
          </Button>
        }
      >
        <p className="mb-3 text-sm text-ink-2">
          请手动输入下列演示用户名和任意非空模拟密码。不要使用真实密码。身份由账号决定，不能自行选择权限。
        </p>
        {demos.map(([id, label, note]) => (
          <div
            key={id}
            className="flex flex-wrap items-center gap-2 border-t border-line py-3 text-sm"
          >
            <span className="w-28 font-mono">{id}</span>
            <span>
              {label} · {note}
            </span>
            <DemoBadge className="ml-auto" />
          </div>
        ))}
        <p className="mt-3 text-sm text-ink-2">
          仅作交互演示：连续失败 3 次后锁定表单 15 秒，生产策略待确认。切换身份请先退出当前会话。
        </p>
      </Modal>
    </AuthFrame>
  );
}
