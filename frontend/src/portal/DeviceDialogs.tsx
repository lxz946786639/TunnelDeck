import { useRouter } from "../lib/router";
import { unavailable } from "./portalApi";
import { waiting } from "../state/fleet";
import Contact from "./Contact";
import { record } from "../state/system";
import { useSession } from "../state/session";
import { useEffect, useState } from "react";
import { Download, ShieldAlert } from "lucide-react";
import { Button, Checkbox, DescList, Field, Input, Mono, Select, Textarea } from "../ds/primitives";
import { Modal, useToast } from "../ds/overlay";
import { Banner } from "../ds/feedback";
import type { Device } from "../data/mock";
import { fmtDate } from "../lib/format";
import { usePortal } from "./store";

export function RenameDialog({ device, onClose }: { device: Device | null; onClose: () => void }) {
  const { renameDevice, devices } = usePortal();
  const toast = useToast();
  const [name, setName] = useState("");
  const [err, setErr] = useState<string | null>(null);
  useEffect(() => {
    if (device) {
      setName(device.name);
      setErr(null);
    }
  }, [device]);
  const save = () => {
    const v = name.trim();
    if (v.length < 2 || v.length > 20) return setErr("设备名称需为 2–20 个字符");
    if (devices.some((d) => d.id !== device!.id && d.name === v))
      return setErr("与本人其他设备名称重复");
    if (!renameDevice(device!.id, v)) return setErr("无权修改此设备");
    onClose();
    toast({ tone: "ok", title: "设备名称已保存", desc: "证书 CN 与序列号不受影响。" });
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
          <Button variant="primary" onClick={save}>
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
          <p className="text-xs text-ink-3">
            证书 CN：<Mono className="text-ink-2">{device.certCN}</Mono>（不可修改）
          </p>
        </div>
      )}
    </Modal>
  );
}

export function DownloadDialog({
  device,
  onClose,
}: {
  device: Device | null;
  onClose: () => void;
}) {
  const toast = useToast();
  const { session } = useSession();
  const [denied, deny] = useState("");
  const [ack, setAck] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    setAck(false);
    deny("");
  }, [device]);
  return (
    <Modal
      open={!!device}
      onClose={onClose}
      title="演示下载设备配置"
      width={480}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button
            variant="primary"
            icon={<Download className="size-3.5" />}
            disabled={!ack || !!denied}
            loading={busy}
            onClick={() => {
              if (!device || !session || !ack || busy) return;
              const reason = unavailable(session, device.id);
              if (reason) return deny(reason);
              record(
                session!.login,
                "配置下载",
                device.id,
                "本人设备 · 仅模拟下载，不输出文件",
                "演示请求",
                "我的 VPN",
              );
              setBusy(true);
              setTimeout(() => {
                setBusy(false);
                onClose();
                toast({
                  tone: "info",
                  title: "原型：未生成真实配置文件",
                  desc: "已记录本设备的演示下载请求，未输出文件或私密凭据。",
                });
              }, 700);
            }}
          >
            确认演示下载
          </Button>
        </>
      }
    >
      {device && (
        <div className="space-y-4">
          <DescList
            items={[
              { label: "设备", value: device.name },
              { label: "证书 CN", value: <Mono>{device.certCN}</Mono> },
              { label: "证书有效期至", value: fmtDate(device.notAfter) },
              { label: "适用平台", value: device.platform },
            ]}
          />
          <Banner tone="warn" title="请妥善保管配置文件">
            配置文件仅供此设备使用，包含该设备的私密凭据。请勿转发、上传或在其他设备上使用；如有泄露请立即申请重签。
          </Banner>
          <p className="text-xs text-ink-2">本次演示下载会记录审计，不生成真实文件。</p>
          {denied && (
            <Banner tone="warn">
              {denied} · <Contact />
            </Banner>
          )}
          <Checkbox checked={ack} onChange={setAck} label="我确认仅在本人此设备上使用该配置" />
        </div>
      )}
    </Modal>
  );
}

export function NewDeviceDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { navigate } = useRouter();
  const { addRequest, devices, requests } = usePortal();
  const toast = useToast();
  const [name, setName] = useState("");
  const [platform, setPlatform] = useState("");
  const [reason, setReason] = useState("");
  const [errs, setErrs] = useState<Record<string, string>>({});
  useEffect(() => {
    if (open) {
      setName("");
      setPlatform("");
      setReason("");
      setErrs({});
    }
  }, [open]);
  const submit = () => {
    const x: Record<string, string> = {};
    const v = name.trim();
    if (v.length < 2 || v.length > 20) x.name = "设备名称需为 2–20 个字符";
    else if (devices.some((d) => d.name === v && d.certStatus !== "revoked"))
      x.name = "与本人现有设备名称重复";
    if (!platform) x.platform = "请选择设备平台";
    if (reason.trim().length < 4) x.reason = "请简要说明用途（至少 4 个字符）";
    setErrs(x);
    if (Object.keys(x).length) return;
    const error = addRequest({
      kind: "new_device",
      platform,
      deviceName: v,
      reason: reason.trim(),
    });
    if (error) return setErrs({ name: error });
    onClose();
    navigate("/portal/devices?requests");
    toast({
      tone: "info",
      title: "申请已提交",
      desc: "当前仅提交申请，尚未签发证书或分配 IP。",
    });
  };
  const pending = requests.filter((r) => r.kind === "new_device" && waiting(r)).length;
  return (
    <Modal
      open={open}
      onClose={onClose}
      title="申请新增设备"
      desc="每位用户最多 3 台有效设备，每台设备使用独立证书。"
      width={480}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" onClick={submit}>
            提交申请
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {pending > 0 && (
          <Banner tone="info">你已有 {pending} 个新增设备申请待审核或已排队，已预占名额。</Banner>
        )}
        <Field label="设备名称" required error={errs.name} hint="例如：出差笔记本">
          <Input value={name} invalid={!!errs.name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label="设备平台" required error={errs.platform}>
          <Select
            value={platform}
            invalid={!!errs.platform}
            onChange={(e) => setPlatform(e.target.value)}
          >
            <option value="">请选择</option>
            {["Windows", "macOS", "Linux", "iOS", "Android"].map((p) => (
              <option key={p}>{p}</option>
            ))}
          </Select>
        </Field>
        <Field label="用途说明" required error={errs.reason}>
          <Textarea
            value={reason}
            invalid={!!errs.reason}
            onChange={(e) => setReason(e.target.value)}
            rows={3}
          />
        </Field>
      </div>
    </Modal>
  );
}

export function ReissueDialog({ device, onClose }: { device: Device | null; onClose: () => void }) {
  const { navigate } = useRouter();
  const { addRequest, requests } = usePortal();
  const toast = useToast();
  const [reason, setReason] = useState("");
  const [err, setErr] = useState<string | null>(null);
  useEffect(() => {
    setReason("");
    setErr(null);
  }, [device]);
  const existing =
    device && requests.find((r) => r.deviceId === device.id && r.kind === "reissue" && waiting(r));
  const submit = () => {
    if (!reason) return setErr("请选择重签原因");
    const error = addRequest({
      kind: "reissue",
      platform: device!.platform,
      deviceName: device!.name,
      deviceId: device!.id,
      reason,
    });
    if (error) return setErr(error);
    onClose();
    navigate("/portal/devices?requests");
    toast({
      tone: "info",
      title: "重签申请已提交",
      desc: "等待管理员审核，批准后仅排队，当前证书不变。",
    });
  };
  return (
    <Modal
      open={!!device}
      onClose={onClose}
      title="申请重签证书"
      width={480}
      footer={
        <>
          <Button onClick={onClose}>取消</Button>
          <Button variant="primary" onClick={submit} disabled={!!existing}>
            提交申请
          </Button>
        </>
      }
    >
      {device && (
        <div className="space-y-4">
          <DescList
            items={[
              { label: "设备", value: device.name },
              { label: "系统", value: device.platform },
              { label: "当前证书序列号", value: <Mono>{device.certSerial}</Mono> },
            ]}
          />
          {existing ? (
            <Banner tone="info">该设备已有重签申请在审批中，请等待处理结果。</Banner>
          ) : (
            <>
              <Field label="重签原因" required error={err}>
                <Select value={reason} invalid={!!err} onChange={(e) => setReason(e.target.value)}>
                  <option value="">请选择</option>
                  <option>证书即将到期</option>
                  <option>设备重装系统</option>
                  <option>怀疑配置文件泄露</option>
                  <option>其他</option>
                </Select>
              </Field>
              <div className="flex gap-2 rounded-md border border-line bg-subtle px-3 py-2 text-xs text-ink-2">
                <ShieldAlert className="size-4 shrink-0 text-ink-3" />
                新证书签发后，旧证书将被吊销，使用旧配置的连接会断开。届时请重新下载配置。
              </div>
            </>
          )}
        </div>
      )}
    </Modal>
  );
}
