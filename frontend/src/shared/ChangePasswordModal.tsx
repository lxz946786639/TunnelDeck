import { useSession } from "../state/session";
import { record } from "../state/system";
import { Modal, useToast } from "../ds/overlay";
import PasswordForm from "./PasswordForm";

export default function ChangePasswordModal({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const toast = useToast();
  const { session, completePasswordChange } = useSession();
  return (
    <Modal
      open={open}
      onClose={onClose}
      title="修改登录密码"
      desc="仅修改 TunnelDeck 登录密码，不影响 VPN 客户端证书。"
      width={460}
    >
      <PasswordForm
        onCancel={onClose}
        onSave={async (current, next) => {
          await completePasswordChange(current, next);
          record(
            session!.login,
            "修改登录密码",
            session!.login,
            "登录凭据已更新",
            "成功",
            session!.role === "user" ? "我的 VPN" : "管理台",
          );
          onClose();
          toast({ tone: "ok", title: "密码已更新", desc: "VPN 客户端证书不受影响。" });
        }}
      />
    </Modal>
  );
}
