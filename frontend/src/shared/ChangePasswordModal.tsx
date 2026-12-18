import { record } from "../state/system";
import { useSession } from "../state/session";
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
  const { session } = useSession();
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
        onSave={() => {
          record(
            session!.login,
            "修改登录密码",
            session!.login,
            "登录凭据变更演示",
            "成功",
            session!.role === "user" ? "我的 VPN" : "管理台",
          );
          onClose();
          toast({ tone: "ok", title: "改密演示已完成", desc: "未保存密码，VPN 证书不受影响。" });
        }}
      />
    </Modal>
  );
}
