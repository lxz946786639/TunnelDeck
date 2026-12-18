import { useSession } from "../state/session";
import { useToast } from "../ds/overlay";
import { DemoBadge } from "../ds/status";
import PasswordForm from "../shared/PasswordForm";
import AuthFrame from "./AuthFrame";

export default function ChangePasswordPage() {
  const { session, logout, completePasswordChange } = useSession();
  const toast = useToast();
  return (
    <AuthFrame
      tools={<DemoBadge />}
      title="首次登录，请修改密码"
      description={<>{session?.login} · 设置新密码后才能继续</>}
    >
      <PasswordForm
        first
        onCancel={logout}
        onSave={async (current, next) => {
          await completePasswordChange(current, next);
          toast({
            tone: "ok",
            title: "密码已更新",
            desc: "请继续使用当前账号访问 TunnelDeck。",
          });
        }}
      />
    </AuthFrame>
  );
}
