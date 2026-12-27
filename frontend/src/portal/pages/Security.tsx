import { useEffect, useState } from "react";
import {
  BadgeCheck,
  KeyRound,
  LogOut,
  MonitorSmartphone,
  Save,
  Send,
  ShieldAlert,
  ShieldCheck,
  UserX,
} from "lucide-react";
import { Button, Card, CardHeader, DescList, Field, Input, PageHeader } from "../../ds/primitives";
import { Banner, LoadingBlock } from "../../ds/feedback";
import { Modal } from "../../ds/overlay";
import { useSession } from "../../state/session";
import { requestFailureMessage, fmtDateTime } from "../../lib/format";
import { accountTypeLabel, myProfile } from "../portalApi";
import { accountSourceLabel } from "../../lib/account";
import { myVerificationRequest, submitVerification } from "../../api/portal";
import type { ApiUserVerificationRequest } from "../../api/types";
import ChangePasswordModal from "../../shared/ChangePasswordModal";
import Contact from "../Contact";

// 证书安全四规则：与「我的证书」页常驻提示、下载弹窗文案保持同一口径。
const certificateSafetyRules = [
  {
    icon: ShieldCheck,
    title: "妥善保管",
    desc: "配置文件包含客户端证书与私钥，等同于 VPN 身份凭据，请仅保存在本人使用的设备上，不要转发、上传或拷贝给他人。",
  },
  {
    icon: UserX,
    title: "请勿外借",
    desc: "每张证书绑定本人身份，外借等同于出借身份，连接记录均会记在您名下。",
  },
  {
    icon: MonitorSmartphone,
    title: "一机一用",
    desc: "一张证书请仅在一台本人设备上使用；更换设备时可迁移配置到新设备，但应同时删除旧设备上的配置。",
  },
  {
    icon: ShieldAlert,
    title: "泄漏或遗失",
    desc: (
      <>
        请及时申请重签，或联系管理员吊销处理；吊销后旧证书与凭据即刻失效。
        <Contact />
      </>
    ),
  },
];

export default function Security() {
  const { session, logout, updateDisplayName } = useSession();
  const me = myProfile(session!);
  const [open, set] = useState(false);
  const [authOpen, setAuthOpen] = useState(false);
  const [name, setName] = useState(me.displayName);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");

  const canApply = me.source === "registration" && me.accountType === "temp" && !me.verified;
  const [verification, setVerification] = useState<ApiUserVerificationRequest | null>(null);
  const [verificationChecked, setVerificationChecked] = useState(false);
  const [realName, setRealName] = useState(me.realName || "");
  const [submitting, setSubmitting] = useState(false);
  const [verificationError, setVerificationError] = useState("");
  const [verificationMessage, setVerificationMessage] = useState("");

  useEffect(() => {
    let cancelled = false;
    setVerificationChecked(false);
    setVerificationError("");
    myVerificationRequest()
      .then((result) => {
        if (cancelled) return;
        setVerification(result.request);
        if (result.request?.real_name) setRealName(result.request.real_name);
      })
      .catch((cause) => {
        if (!cancelled) setVerificationError(requestFailureMessage(cause, "认证申请状态读取失败"));
      })
      .finally(() => {
        if (!cancelled) setVerificationChecked(true);
      });
    return () => {
      cancelled = true;
    };
  }, [canApply, session?.userId]);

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

  const openAuth = () => {
    setVerificationError("");
    setVerificationMessage("");
    setAuthOpen(true);
  };

  const applyVerification = async () => {
    if (submitting) return;
    const value = realName.trim();
    if (Array.from(value).length < 1 || Array.from(value).length > 64) {
      setVerificationError("真实姓名长度必须为 1–64 位");
      return;
    }
    setSubmitting(true);
    setVerificationError("");
    setVerificationMessage("");
    try {
      const result = await submitVerification(value);
      setVerification(result.request);
      setVerificationMessage("认证申请已提交，请等待管理员审批。");
    } catch (cause) {
      setVerificationError(requestFailureMessage(cause, "认证申请提交失败"));
    } finally {
      setSubmitting(false);
    }
  };

  const verificationLabel = me.verified
    ? "已认证"
    : verification?.state === "pending"
      ? "待审批"
      : verification?.state === "rejected"
        ? "未通过，可重新申请"
        : "未认证";
  const canSubmitVerification =
    canApply && verificationChecked && verification?.state !== "pending";

  return (
    <>
      <PageHeader title="个人安全" desc="显示姓名可自行修改；真实姓名和认证状态由认证审批维护。" />
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
        <Card>
          <CardHeader title="本人资料" />
          <div className="p-5">
            <div className="space-y-4">
              {error && <Banner tone="bad">{error}</Banner>}
              {saved && <Banner tone="ok">姓名已更新，页面顶部与菜单会同步显示新姓名。</Banner>}
              <Field label="显示姓名" required hint="1–64 位">
                <Input
                  value={name}
                  maxLength={64}
                  onChange={(e) => {
                    setName(e.target.value);
                    setSaved(false);
                  }}
                />
              </Field>
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="primary"
                  icon={<Save size={15} />}
                  disabled={!dirty}
                  loading={saving}
                  onClick={() => void saveName()}
                >
                  保存姓名
                </Button>
                {canApply && (
                  <Button variant="secondary" icon={<BadgeCheck size={15} />} onClick={openAuth}>
                    认证
                  </Button>
                )}
              </div>
            </div>
            <div className="mt-4 border-t border-line pt-4">
              <DescList
                cols={1}
                items={[
                  { label: "登录名", value: me.login },
                  { label: "角色", value: "普通用户" },
                  { label: "账号来源", value: accountSourceLabel(me.source) },
                  { label: "账号类型", value: accountTypeLabel(me.accountType) },
                  { label: "认证状态", value: verificationLabel },
                  { label: "有效期", value: me.expiresAt ? fmtDateTime(me.expiresAt) : "长期" },
                  { label: "账号状态", value: me.status === "active" ? "正常" : "受限" },
                ]}
              />
              {me.verified && verification?.state === "approved" && verification.review_note && (
                <Banner tone="neutral" className="mt-4">
                  实名认证审批意见：{verification.review_note}
                </Banner>
              )}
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
        <Card className="md:col-span-2">
          <CardHeader title="证书安全" desc="证书与配置文件等同于您的 VPN 身份，请遵守以下规则。" />
          <ul className="divide-y divide-line">
            {certificateSafetyRules.map((rule) => (
              <li key={rule.title} className="flex gap-3 px-5 py-3.5">
                <span className="mt-0.5 grid size-8 shrink-0 place-items-center rounded-full bg-brand-soft text-brand">
                  <rule.icon className="size-4" />
                </span>
                <div className="min-w-0">
                  <p className="text-sm font-medium text-ink">{rule.title}</p>
                  <p className="mt-0.5 text-sm leading-relaxed text-ink-2">{rule.desc}</p>
                </div>
              </li>
            ))}
          </ul>
        </Card>
      </div>
      <Modal
        open={authOpen}
        title="实名认证"
        onClose={() => setAuthOpen(false)}
        footer={
          <>
            <Button onClick={() => setAuthOpen(false)}>关闭</Button>
            {canSubmitVerification && (
              <Button
                variant="primary"
                icon={<Send size={15} />}
                loading={submitting}
                onClick={() => void applyVerification()}
              >
                提交认证申请
              </Button>
            )}
          </>
        }
      >
        <div className="space-y-4">
          {!verificationChecked ? (
            <LoadingBlock rows={3} />
          ) : (
            <>
              <DescList
                cols={1}
                items={[
                  { label: "认证状态", value: verificationLabel },
                  { label: "真实姓名", value: me.realName || "未填写" },
                  {
                    label: "申请说明",
                    value:
                      "仅注册的未认证临时用户可发起认证，管理员审批通过后转为已认证的长期用户。",
                  },
                ]}
              />
              {verification?.state === "pending" && (
                <Banner tone="info">
                  认证申请待管理员审批，申请姓名：{verification.real_name}。
                </Banner>
              )}
              {verification?.state === "rejected" && (
                <Banner tone="warn">
                  <p>上一次认证申请未通过，可核对真实姓名后重新提交。</p>
                  {verification.review_note && (
                    <p className="mt-1.5 border-t border-warn-line pt-1.5">
                      审批意见：{verification.review_note}
                    </p>
                  )}
                </Banner>
              )}
              {verificationError && <Banner tone="bad">{verificationError}</Banner>}
              {verificationMessage && <Banner tone="ok">{verificationMessage}</Banner>}
              {canApply && verification?.state !== "pending" && (
                <Field label="真实姓名" required hint="1–64 位，提交后由管理员审批">
                  <Input
                    value={realName}
                    maxLength={64}
                    placeholder="请输入真实姓名"
                    disabled={submitting}
                    onChange={(e) => {
                      setRealName(e.target.value);
                      setVerificationMessage("");
                      setVerificationError("");
                    }}
                  />
                </Field>
              )}
              {me.verified && (
                <div className="flex items-center gap-2 text-sm text-ok">
                  <BadgeCheck size={17} />
                  已完成实名认证，账号长期有效。
                </div>
              )}
            </>
          )}
        </div>
      </Modal>
      <ChangePasswordModal open={open} onClose={() => set(false)} />
    </>
  );
}
