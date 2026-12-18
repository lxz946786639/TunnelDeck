import { useState } from "react";
import { Modal } from "../ds/overlay";
export default function Contact() {
  const [open, set] = useState(false);
  return (
    <>
      <button
        className="min-h-9 text-sm font-medium text-brand hover:underline"
        onClick={() => set(true)}
      >
        联系管理员
      </button>
      <Modal open={open} onClose={() => set(false)} title="联系管理员" width={420}>
        <p className="mb-3 text-sm">
          请在内部服务台提交 VPN 工单，注明设备名、问题发生时间与页面提示。请勿附上密码或配置文件。
        </p>
        <a
          className="text-sm text-brand underline"
          href="mailto:vpn-support@example.org?subject=TunnelDeck%20VPN"
        >
          vpn-support@example.org（演示邮箱）
        </a>
      </Modal>
    </>
  );
}
