import { useState } from "react";
import { KeyRound, LogOut } from "lucide-react";
import { Card, CardHeader, PageHeader, DescList, Button } from "../../ds/primitives";
import { useSession } from "../../state/session";
import { myProfile } from "../portalApi";
import { fmtDateTime } from "../../lib/format";
import ChangePasswordModal from "../../shared/ChangePasswordModal";
import Contact from "../Contact";
export default function Security() {
  const { session, logout } = useSession(),
    me = myProfile(session!),
    [open, set] = useState(false);
  return (
    <>
      <PageHeader title="个人安全" desc="账号资料由管理员维护。修改登录密码不会影响设备证书。" />
      <div className="grid gap-4 md:grid-cols-2">
        <Card>
          <CardHeader title="本人资料" />
          <div className="p-5">
            <DescList
              cols={1}
              items={[
                { label: "姓名", value: me.displayName },
                { label: "登录名", value: me.login },
                { label: "角色", value: "普通用户" },
                { label: "账号类型", value: me.accountType === "temp" ? "临时账号" : "长期账号" },
                { label: "有效期", value: me.expiresAt ? fmtDateTime(me.expiresAt) : "长期" },
                { label: "账号状态", value: me.status === "active" ? "正常" : "受限" },
              ]}
            />
            <Contact />
          </div>
        </Card>
        <Card>
          <CardHeader title="登录与安全" />
          <div className="space-y-5 p-5">
            <p className="text-sm text-ink-2">
              本次登录 · {fmtDateTime(session!.startedAt)}（北京时间）
            </p>
            <Button
              className="min-h-11 w-full"
              icon={<KeyRound size={16} />}
              onClick={() => set(true)}
            >
              修改登录密码
            </Button>
            <Button className="min-h-11 w-full" icon={<LogOut size={16} />} onClick={logout}>
              退出登录
            </Button>
          </div>
        </Card>
      </div>
      <ChangePasswordModal open={open} onClose={() => set(false)} />
    </>
  );
}
