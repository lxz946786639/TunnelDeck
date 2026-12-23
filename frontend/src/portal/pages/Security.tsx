import { useState } from "react";
import { KeyRound, LogOut, Save } from "lucide-react";
import { Button, Card, CardHeader, PageHeader, DescList, Field, Input } from "../../ds/primitives";
import { Banner } from "../../ds/feedback";
import { useSession } from "../../state/session";
import { requestFailureMessage } from "../../lib/format";
import { myProfile } from "../portalApi";
import { fmtDateTime } from "../../lib/format";
import ChangePasswordModal from "../../shared/ChangePasswordModal";
import Contact from "../Contact";

export default function Security() {
  const { session, logout, updateDisplayName } = useSession();
  const me = myProfile(session!);
  const [open, set] = useState(false);
  const [name, setName] = useState(me.displayName);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");

  const dirty = name.trim() !== me.displayName;

  const saveName = async () => {
    if (!dirty || saving) return;
    setSaving(true);
    setError("");
    setSaved(false);
    try {
      await updateDisplayName(name.trim());
      setSaved(true);
    } catch (cause) {
      setError(requestFailureMessage(cause, "姓名修改失败"));
    } finally {
      setSaving(false);
    }
  };

  return (
    <>
      <PageHeader title="个人安全" desc="姓名可自行修改，其余资料由管理员维护。修改登录密码不会影响证书。" />
      <div className="grid gap-4 md:grid-cols-2">
        <Card>
          <CardHeader title="本人资料" />
          <div className="p-5">
            <div className="space-y-4">
              {error && <Banner tone="bad">{error}</Banner>}
              {saved && <Banner tone="ok">姓名已更新，页面顶部与菜单会同步显示新姓名。</Banner>}
              <Field label="姓名" required hint="1–64 位">
                <Input
                  value={name}
                  maxLength={64}
                  onChange={(e) => {
                    setName(e.target.value);
                    setSaved(false);
                  }}
                />
              </Field>
              <div>
                <Button variant="primary" icon={<Save size={15} />} disabled={!dirty} loading={saving} onClick={() => void saveName()}>
                  保存姓名
                </Button>
              </div>
            </div>
            <div className="mt-4 border-t border-line pt-4">
              <DescList
                cols={1}
                items={[
                  { label: "登录名", value: me.login },
                  { label: "角色", value: "普通用户" },
                  { label: "账号类型", value: me.accountType === "temp" ? "临时账号" : "长期账号" },
                  { label: "有效期", value: me.expiresAt ? fmtDateTime(me.expiresAt) : "长期" },
                  { label: "账号状态", value: me.status === "active" ? "正常" : "受限" },
                ]}
              />
            </div>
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
