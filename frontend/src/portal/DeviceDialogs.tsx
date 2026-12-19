import { useRouter } from "../lib/router";
import { unavailable } from "./portalApi";
import Contact from "./Contact";
import { useState, useEffect } from "react";
import { Download, ShieldAlert } from "lucide-react";
import { Button, Checkbox, DescList, Field, Input, Mono, Select, Textarea } from "../ds/primitives";
import { Tag } from "../ds/status";
import { Modal, useToast } from "../ds/overlay";
import { Banner } from "../ds/feedback";
import { fmtDate } from "../lib/format";
import { usePortal, type PortalDevice } from "./store";
import { downloadMyDeviceProfile } from "../api/portal";

export function RenameDialog({ device, onClose }: { device: PortalDevice | null; onClose: () => void }) {
  const { renameDevice, devices } = usePortal();
  const toast = useToast();
  const [name, setName] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (device) {
      setName(device.name);
      setErr(null);
    }
  }, [device]);
  const save = async () => {
    const v = name.trim();
    if (v.length < 2 || v.length > 20) return setErr("设备名称需为 2–20 个字符");
    if (devices.some((d) => d.id !== device!.id && d.name === v)) return setErr("与本人其他设备名称重复");
    setBusy(true);
    try {
      await renameDevice(device!.id, v);
      onClose();
      toast({ tone: "ok", title: "设备名称已保存", desc: "证书 CN 与序列号不受影响。" });
    } catch (cause) {
      setErr(cause instanceof Error ? cause.message : "保存失败");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={!!device}
      onClose={onClose}
      title="修改设备名称"
      desc="设备名称仅用于本人识别，不会改变证书 CN。"
      width={440}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" loading={busy} onClick={save}>
            保存
          </Button>
        </>
      }
    >
      {device && (
        <div className="space-y-4">
          <Field label="设备名称" required error={err} hint="2–20 个字符">
            <Input
              value={name}
              invalid={!!err}
              onChange={(e) => setName(e.target.value)}
              autoComplete="off"
            />
          </Field>
          {device.current_cn && (
            <p className="text-xs text-ink-3">
              证书 CN：<Mono className="text-ink-2">{device.current_cn}</Mono>（不可修改）
            </p>
          )}
        </div>
      )}
    </Modal>
  );
}

export function DownloadDialog({ device, onClose }: { device: PortalDevice | null; onClose: () => void }) {
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    setError("");
  }, [device]);
  const download = async () => {
    if (!device || busy) return;
    setBusy(true);
    setError("");
    try {
      const blob = await downloadMyDeviceProfile(device.id);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = device.name.replace(/[^\w.-]/g, "_") + ".ovpn";
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      onClose();
      toast({ tone: "ok", title: "配置已开始下载", desc: "请妥善保管，不要转发给他人。" });
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "下载失败");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={!!device}
      onClose={onClose}
      title="下载设备配置"
      width={480}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" icon={<Download className="size-3.5" />} loading={busy} onClick={download}>
            下载 .ovpn
          </Button>
        </>
      }
    >
      {device && (
        <div className="space-y-4">
          <Banner tone="neutral">
            配置文件包含本设备的客户端证书与私钥，仅限本人使用。下载会记录审计，不会在页面回显内容。连接时需要输入 VPN 用户名密码（由管理员生成，不会写入配置文件）。
          </Banner>
          {error && (
            <Banner tone="bad" title="下载失败">
              {error} · <Contact />
            </Banner>
          )}
          <DescList
            cols={1}
            items={[
              { label: "设备", value: device.name },
              { label: <span className="inline-flex items-center gap-1.5">平台 <Tag tone="neutral">标签</Tag></span>, value: device.platform },
              { label: "创建时间", value: fmtDate(device.created_at) },
            ]}
          />
        </div>
      )}
    </Modal>
  );
}

export function NewDeviceDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { addRequest, devices } = usePortal();
  const toast = useToast();
  const [name, setName] = useState("");
  const [platform, setPlatform] = useState("Windows");
  const [reason, setReason] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (open) {
      setName("");
      setPlatform("Windows");
      setReason("");
      setErr("");
    }
  }, [open]);
  const submit = async () => {
    const v = name.trim();
    if (v.length < 2 || v.length > 20) return setErr("设备名称需为 2–20 个字符");
    if (devices.some((d) => d.name === v)) return setErr("与本人现有设备重名");
    setBusy(true);
    try {
      await addRequest({ kind: "new_device", deviceName: v, platform, reason: reason.trim() });
      onClose();
      toast({ tone: "ok", title: "申请已提交", desc: "等待管理员审核，批准并签发后方可下载。" });
    } catch (cause) {
      setErr(cause instanceof Error ? cause.message : "提交失败");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={open}
      onClose={onClose}
      title="申请新增设备"
      desc="新增设备需管理员审核，批准并签发证书后才能下载配置。"
      width={480}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" loading={busy} onClick={submit}>
            提交申请
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {err && <Banner tone="warn">{err}</Banner>}
        <Field label="设备名称" required error={err.includes("名称") ? err : null} hint="2–20 个字符">
          <Input value={name} maxLength={20} onChange={(e) => setName(e.target.value)} autoComplete="off" />
        </Field>
        <Field label="类型 / 系统">
          <Select value={platform} onChange={(e) => setPlatform(e.target.value)}>
            {["Windows", "macOS", "Linux", "iOS", "Android"].map((p) => (
              <option key={p}>{p}</option>
            ))}
          </Select>
        </Field>
        <Field label="申请理由（可选）">
          <Textarea value={reason} maxLength={200} rows={2} onChange={(e) => setReason(e.target.value)} />
        </Field>
      </div>
    </Modal>
  );
}

export function ReissueDialog({ device, onClose }: { device: PortalDevice | null; onClose: () => void }) {
  const { addRequest } = usePortal();
  const toast = useToast();
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (device) setReason("");
  }, [device]);
  const submit = async () => {
    if (!device) return;
    setBusy(true);
    try {
      await addRequest({
        kind: "reissue",
        deviceId: device.id,
        deviceName: device.name,
        platform: device.platform,
        reason: reason.trim() || "证书即将到期或已过期，申请重签",
      });
      onClose();
      toast({ tone: "ok", title: "重签申请已提交", desc: "等待管理员审核。" });
    } catch (cause) {
      toast({ tone: "bad", title: "提交失败", desc: cause instanceof Error ? cause.message : "" });
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      open={!!device}
      onClose={onClose}
      title="申请证书重签"
      desc="重签需管理员审核，批准并签发后才能下载新配置。"
      width={480}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" loading={busy} onClick={submit}>
            提交申请
          </Button>
        </>
      }
    >
      {device && (
        <div className="space-y-4">
          <Banner tone="neutral">
            设备“{device.name}”当前证书状态：{device.certStatus === "expired" ? "已过期" : device.certStatus === "revoked" ? "已吊销" : "即将到期或不安全"}。重签将生成新证书，旧证书会被吊销。
          </Banner>
          <Field label="申请理由（可选）">
            <Textarea value={reason} maxLength={200} rows={2} onChange={(e) => setReason(e.target.value)} />
          </Field>
        </div>
      )}
    </Modal>
  );
}
