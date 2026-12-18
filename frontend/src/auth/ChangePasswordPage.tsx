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
        onSave={() => {
          completePasswordChange();
          toast({
            tone: "ok",
            title: "首次改密演示已完成",
            desc: "未保存密码，VPN 证书不受影响。",
          });
        }}
      />
    </AuthFrame>
  );
}
