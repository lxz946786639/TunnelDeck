import { useState } from "react";
import { requestFailureMessage } from "../lib/format";
import { Button, Field, PasswordInput } from "../ds/primitives";
import { Modal } from "../ds/overlay";
import { useSession } from "../state/session";
import { useSystemSettings } from "../state/systemSettings";

export default function ChangePasswordModal({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const { completePasswordChange } = useSession();
  const settings = useSystemSettings();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async () => {
    if (!current || !next) return setError("请填写当前密码与新密码");
    if (Array.from(next.trim()).length < settings.password_min_length)
      return setError(`新密码至少 ${settings.password_min_length} 位`);
    if (current === next) return setError("新密码不能与当前密码相同");
    if (next !== confirm) return setError("两次输入的新密码不一致");
    setBusy(true);
    setError("");
    try {
      await completePasswordChange(current, next);
      setCurrent("");
      setNext("");
      setConfirm("");
      onClose();
    } catch (cause) {
      setError(requestFailureMessage(cause, "密码修改失败"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="修改密码"
      desc="修改成功后将自动保持登录，无需重新输入密码。"
      width={440}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" loading={busy} onClick={submit}>
            确认修改
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {error && <p className="text-sm text-bad">{error}</p>}
        <Field label="当前密码" required>
          <PasswordInput
            value={current}
            onChange={(e) => setCurrent(e.target.value)}
            autoComplete="current-password"
          />
        </Field>
        <Field
          label="新密码"
          required
          hint={`至少 ${settings.password_min_length} 位，且不能与当前密码相同`}
        >
          <PasswordInput
            value={next}
            onChange={(e) => setNext(e.target.value)}
            autoComplete="new-password"
          />
        </Field>
        <Field label="确认新密码" required>
          <PasswordInput
            value={confirm}
            onChange={(e) => setConfirm(e.target.value)}
            autoComplete="new-password"
          />
        </Field>
      </div>
    </Modal>
  );
}
