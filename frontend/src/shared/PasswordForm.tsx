import { useState, type FormEvent } from "react";
import { Button, Field, Input, PasswordInput } from "../ds/primitives";
import { useSystemSettings } from "../state/systemSettings";

export default function PasswordForm({
  onSave,
  onCancel,
  first = false,
}: {
  onSave: (currentPassword: string, newPassword: string) => void | Promise<void>;
  onCancel: () => void;
  first?: boolean;
}) {
  const settings = useSystemSettings();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  async function submit(e: FormEvent) {
    e.preventDefault();
    const issues: Record<string, string> = {};
    if (!current.trim()) issues.current = "请输入当前密码";
    if (Array.from(next.trim()).length < settings.password_min_length)
      issues.next = `新密码至少 ${settings.password_min_length} 位`;
    else if (current === next) issues.next = "新密码不能与当前密码相同";
    if (!confirm) issues.confirm = "请再次输入新密码";
    else if (confirm !== next) issues.confirm = "两次输入的新密码不一致";
    setErrors(issues);
    if (!Object.keys(issues).length) await onSave(current, next);
  }
  return (
    <form className="space-y-4" onSubmit={submit} noValidate autoComplete="off">
      <Field label="当前密码" htmlFor="current" error={errors.current}>
        <Input
          type="password"
          id="current"
          autoComplete="off"
          placeholder="请输入当前密码"
          value={current}
          invalid={!!errors.current}
          onChange={(e) => setCurrent(e.target.value)}
        />
      </Field>
      <Field
        label="新密码"
        htmlFor="next"
        error={errors.next}
        hint={`新密码至少 ${settings.password_min_length} 位，且不能与当前密码相同。`}
      >
        <PasswordInput
          id="next"
          autoComplete="new-password"
          placeholder="请输入新密码"
          value={next}
          invalid={!!errors.next}
          onChange={(e) => setNext(e.target.value)}
        />
      </Field>
      <Field label="确认新密码" htmlFor="confirm" error={errors.confirm}>
        <PasswordInput
          id="confirm"
          autoComplete="new-password"
          placeholder="请再次输入新密码"
          value={confirm}
          invalid={!!errors.confirm}
          onChange={(e) => setConfirm(e.target.value)}
        />
      </Field>
      <div className="flex items-center justify-end gap-3 pt-2">
        <Button size={first ? "lg" : "md"} onClick={onCancel}>
          {first ? "退出登录" : "取消"}
        </Button>
        <Button type="submit" className={first ? "flex-1" : ""} variant="primary">
          {first ? "提交并继续" : "保存"}
        </Button>
      </div>
    </form>
  );
}
