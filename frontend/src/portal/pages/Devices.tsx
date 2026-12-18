import { Link, useRouter } from "../../lib/router";
import { useSession } from "../../state/session";
import { Bytes } from "../../ds/status";
import { waiting, stages } from "../../state/fleet";
import { myConnections, unavailable } from "../portalApi";
import Contact from "../Contact";
import { useState } from "react";
import { Download, Laptop, Monitor, Pencil, Plus, RefreshCcw, Smartphone } from "lucide-react";
import { Button, Card, CardHeader, DescList, Mono, PageHeader } from "../../ds/primitives";
import { Tag, Unverified, certStatusMeta } from "../../ds/status";
import { EmptyState, ErrorState, LoadingBlock, Banner } from "../../ds/feedback";
import type { Device } from "../../data/mock";
import { daysUntil, fmtDate, fmtDateTime, fmtRelative } from "../../lib/format";
import { useProtoState } from "../../state/proto";
import { usePortal } from "../store";
import { MAX_DEVICES } from "../portalApi";
import { DownloadDialog, NewDeviceDialog, ReissueDialog, RenameDialog } from "../DeviceDialogs";
import { cx } from "../../ds/cx";

export function PlatformIcon({
  p,
  className = "size-5",
}: {
  p: Device["platform"];
  className?: string;
}) {
  if (p === "iOS" || p === "Android") return <Smartphone className={className} />;
  if (p === "Linux") return <Monitor className={className} />;
  return <Laptop className={className} />;
}

export function CertTag({ d }: { d: Device }) {
  if ("failed" in d && d.failed) return <Tag tone="bad">核验失败</Tag>;
  if ("unissued" in d && d.unissued) return <Tag>未签发</Tag>;
  const m = certStatusMeta[d.certStatus];
  return (
    <Tag tone={m.tone} icon={m.icon}>
      {m.label}
    </Tag>
  );
}

export function expiryText(d: Device) {
  if (d.certStatus === "revoked") return "已吊销，不可使用";
  if (!d.notAfter) return "尚未签发";
  const n = daysUntil(d.notAfter);
  if (n < 0) return `已于 ${fmtDate(d.notAfter)} 过期`;
  return `${fmtDate(d.notAfter)} 到期（剩余 ${n} 天）`;
}

export default function Devices({ id }: { id: string }) {
  const { navigate, path } = useRouter();
  const progress = path === "/portal/devices?requests",
    { session } = useSession();
  const rows = myConnections(session!);
  const { state, setState } = useProtoState();
  const { devices, requests, stale } = usePortal();
  const [rename, setRename] = useState<Device | null>(null);
  const [download, setDownload] = useState<Device | null>(null);
  const [reissue, setReissue] = useState<Device | null>(null);
  const [newOpen, setNewOpen] = useState(false);

  const list = state === "empty" ? [] : devices;
  const active = devices.filter((d) => d.certStatus !== "revoked");
  const pendingNew = requests.filter((r) => r.kind === "new_device" && waiting(r)).length;
  const full = active.length + pendingNew >= MAX_DEVICES;

  if (id && state === "loading")
    return (
      <Card>
        <LoadingBlock rows={5} />
      </Card>
    );
  if (id && state === "error")
    return (
      <Card>
        <ErrorState onRetry={() => setState("normal")} />
        <div className="px-4">
          <Contact />
        </div>
      </Card>
    );
  if (id && state === "empty")
    return (
      <Card>
        <EmptyState
          title="暂无设备记录"
          action={
            <Link to="/portal/devices" className="text-brand">
              返回我的设备
            </Link>
          }
        />
      </Card>
    );
  if (id) {
    const d = devices.find((x) => x.id === id),
      reason = unavailable(session!, id),
      history = rows.filter((c) => c.deviceId === id);
    return (
      <>
        <Link className="inline-block py-3 text-sm text-brand" to="/portal/devices">
          返回我的设备
        </Link>
        {!d ? (
          <Banner tone="warn">
            {reason} · <Contact />
          </Banner>
        ) : (
          <>
            <PageHeader title={d.name} desc={d.platform + " · " + (d.fixedIp || "未配置固定 IP")} />
            <Card className="mb-4 p-5">
              <DescList
                items={[
                  { label: "证书状态", value: <CertTag d={d} /> },
                  { label: "有效期", value: fmtDate(d.notBefore) + " 至 " + fmtDate(d.notAfter) },
                  {
                    label: "下行合计",
                    value: <Bytes value={history.reduce((n, c) => n + c.bytesIn, 0)} />,
                  },
                  {
                    label: "上行合计",
                    value: <Bytes value={history.reduce((n, c) => n + c.bytesOut, 0)} />,
                  },
                ]}
              />
              {reason && (
                <Banner tone="warn" className="mt-4">
                  {reason} · <Contact />
                </Banner>
              )}
              <div className="mt-4 flex flex-wrap gap-2">
                {" "}
                <Button
                  className="min-h-11 flex-auto"
                  variant="primary"
                  disabled={!!reason}
                  onClick={() => setDownload(d)}
                  icon={<Download size={16} />}
                >
                  演示下载配置
                </Button>
                {d.certStatus !== "revoked" && (
                  <>
                    <Button
                      className="min-h-11 flex-auto"
                      icon={<Pencil size={16} />}
                      onClick={() => setRename(d)}
                    >
                      改名
                    </Button>
                    {!d.unissued &&
                      (requests.some((r) => r.deviceId === d.id && waiting(r)) ? (
                        <Button
                          className="min-h-11 flex-auto"
                          onClick={() => navigate("/portal/devices?requests")}
                        >
                          查看重签进度
                        </Button>
                      ) : (
                        <Button className="min-h-11 flex-auto" onClick={() => setReissue(d)}>
                          申请重签
                        </Button>
                      ))}
                  </>
                )}
                <Button
                  className="min-h-11 flex-auto"
                  disabled={full}
                  onClick={() => setNewOpen(true)}
                >
                  申请新增设备
                </Button>
              </div>
              {full && (
                <p className="mt-2 text-xs text-ink-2">设备名额已满（含预占），不能新增设备。</p>
              )}
              <Link className="mt-3 inline-block text-sm text-brand" to="/portal/devices?requests">
                查看申请进度
              </Link>
              <RenameDialog device={rename} onClose={() => setRename(null)} />
              <NewDeviceDialog open={newOpen} onClose={() => setNewOpen(false)} />
              <ReissueDialog device={reissue} onClose={() => setReissue(null)} />
            </Card>
            <Card>
              <CardHeader title="本机连接历史" desc="北京时间 · 仅统计该设备" />
              {!history.length && <EmptyState compact title="暂无连接" />}
              {history.map((c) => (
                <div
                  key={c.id}
                  className="flex flex-wrap justify-between gap-2 border-t border-line p-4 text-sm"
                >
                  <div>
                    {fmtDateTime(c.startedAt)} 至{" "}
                    {c.endedAt
                      ? fmtDateTime(c.endedAt) + (c.inferred ? "（推断）" : "")
                      : stale
                        ? "未知"
                        : "在线"}
                    <p className="text-xs text-ink-3">
                      来源 {c.sourceAddr} · VPN {c.vpn}
                    </p>
                  </div>
                  <div>
                    ↓ <Bytes value={c.bytesIn} /> · ↑ <Bytes value={c.bytesOut} />
                  </div>
                </div>
              ))}
            </Card>
            <DownloadDialog device={download} onClose={() => setDownload(null)} />
          </>
        )}
      </>
    );
  }
  return (
    <>
      <PageHeader
        title="我的设备"
        desc="每台设备对应一张独立的 VPN 客户端证书。设备名称可修改，证书 CN 与序列号由系统分配。"
        actions={
          <Button
            variant="primary"
            icon={<Plus className="size-3.5" />}
            className="min-h-11"
            disabled={full || state === "loading" || state === "error"}
            onClick={() => setNewOpen(true)}
          >
            申请新增设备
          </Button>
        }
      />

      {state === "loading" ? (
        <Card>
          <LoadingBlock rows={6} />
        </Card>
      ) : state === "error" ? (
        <Card>
          <ErrorState requestId="req-5d02b7e1" onRetry={() => setState("normal")} />
        </Card>
      ) : (
        <>
          <div className="mb-4 flex gap-2">
            <Button
              className="min-h-10"
              variant={progress ? "secondary" : "primary"}
              onClick={() => navigate("/portal/devices")}
            >
              设备列表
            </Button>
            <Button
              className="min-h-10"
              variant={progress ? "primary" : "secondary"}
              onClick={() => navigate("/portal/devices?requests")}
            >
              申请进度 · {requests.filter(waiting).length} 处理中
            </Button>
          </div>
          <div className="mb-4 flex flex-wrap items-center gap-x-4 gap-y-2 text-sm text-ink-2">
            <span>
              已占用 <span className="font-semibold text-ink">{active.length + pendingNew}</span> /{" "}
              {MAX_DEVICES} 个设备名额
            </span>
            <span className="text-xs text-ink-3">
              已吊销设备不占用名额；审核或排队中的新增申请会预占名额。
            </span>
          </div>
          {full && (
            <Banner tone="neutral" className="mb-4">
              设备名额已满。如需更换设备，请先联系管理员吊销不再使用的设备证书。
              <Contact />
            </Banner>
          )}
          {!progress &&
            (list.length === 0 ? (
              <Card>
                <EmptyState
                  title="还没有设备"
                  desc="提交新增设备申请，管理员审批并签发证书后即可下载配置。"
                  action={
                    <Button
                      variant="primary"
                      disabled={full}
                      size="sm"
                      onClick={() => setNewOpen(true)}
                    >
                      申请新增设备
                    </Button>
                  }
                />
              </Card>
            ) : (
              <div className="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3">
                {list.map((d) => {
                  const reason = unavailable(session!, d.id);
                  const pendingReissue = requests.some(
                    (r) => r.deviceId === d.id && r.kind === "reissue" && waiting(r),
                  );
                  return (
                    <Card
                      key={d.id}
                      className={cx("flex flex-col", d.certStatus === "revoked" && "bg-subtle")}
                    >
                      <div className="flex items-start justify-between gap-3 border-b border-line px-4 py-3">
                        <div className="flex min-w-0 items-center gap-2.5">
                          <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-unk-soft text-ink-2">
                            <PlatformIcon p={d.platform} />
                          </span>
                          <div className="min-w-0">
                            <Link
                              className="block truncate font-medium text-brand"
                              to={"/portal/devices/" + d.id}
                            >
                              {d.name}
                            </Link>
                            <p className="text-xs text-ink-3">
                              {["Android", "iOS"].includes(d.platform) ? "移动设备" : "计算机"} ·{" "}
                              {d.platform}
                            </p>
                          </div>
                        </div>
                        <CertTag d={d} />
                      </div>
                      <div className="flex-1 px-4 py-3">
                        <DescList
                          cols={1}
                          items={[
                            {
                              label: "设备状态",
                              value:
                                d.certStatus === "revoked"
                                  ? "已停用"
                                  : d.failed
                                    ? "异常"
                                    : d.unissued
                                      ? "待配置"
                                      : stale
                                        ? "未知"
                                        : rows.some((c) => c.deviceId === d.id && !c.endedAt)
                                          ? "在线"
                                          : "离线",
                            },
                            {
                              label: "有效期",
                              value: (
                                <span className={cx(d.certStatus === "expiring" && "text-warn")}>
                                  {expiryText(d)}
                                </span>
                              ),
                            },
                            {
                              label: "固定 IP",
                              value: d.fixedIp ?? (
                                <Unverified
                                  kind="未配置"
                                  note="新平台地址池待核实，暂未分配固定 IP"
                                />
                              ),
                            },
                            {
                              label: "最近连接",
                              value: d.lastSeenAt
                                ? `${fmtDateTime(d.lastSeenAt)}（${fmtRelative(d.lastSeenAt)}）`
                                : "从未连接",
                            },
                          ]}
                        />
                        {reason && (
                          <div className="mt-2 text-xs text-warn">
                            {reason} · <Contact />
                          </div>
                        )}
                        {pendingReissue && (
                          <p className="mt-3 rounded-md bg-brand-soft px-2.5 py-1.5 text-xs text-brand">
                            重签申请处理中
                          </p>
                        )}
                      </div>
                      <Button
                        className="mx-4 mb-3 min-h-10"
                        onClick={() => navigate("/portal/devices/" + d.id)}
                      >
                        设备详情
                      </Button>
                      {d.certStatus !== "revoked" && (
                        <div className="flex flex-wrap gap-2 border-t border-line px-4 py-3">
                          <Button
                            size="sm"
                            variant="primary"
                            icon={<Download className="size-3.5" />}
                            disabled={!!reason}
                            className="min-h-11 flex-auto"
                            onClick={() => setDownload(d)}
                          >
                            演示下载配置
                          </Button>
                          <Button
                            className="min-h-11 flex-auto"
                            size="sm"
                            icon={<Pencil className="size-3.5" />}
                            onClick={() => setRename(d)}
                          >
                            改名
                          </Button>
                          <Button
                            className="min-h-11 flex-auto"
                            size="sm"
                            icon={<RefreshCcw className="size-3.5" />}
                            disabled={d.unissued}
                            onClick={() =>
                              pendingReissue ? navigate("/portal/devices?requests") : setReissue(d)
                            }
                          >
                            {pendingReissue ? "查看重签进度" : "申请重签"}
                          </Button>
                        </div>
                      )}
                    </Card>
                  );
                })}
              </div>
            ))}

          {progress && (
            <Card className="mt-5">
              <CardHeader
                title="我的申请"
                desc="新增设备与证书重签均需管理员审核。批准后仅排队，未签发前无法下载新配置。"
              />
              {requests.length === 0 ? (
                <EmptyState compact title="暂无申请" />
              ) : (
                <ul className="divide-y divide-line">
                  {requests.map((r) => (
                    <li
                      key={r.id}
                      className="flex flex-wrap items-center justify-between gap-2 px-4 py-3"
                    >
                      <div className="min-w-0 break-all">
                        <p className="text-sm text-ink">
                          {r.kind === "new_device" ? "新增设备" : "证书重签"} · {r.deviceName}
                        </p>
                        <p className="text-xs text-ink-3">
                          {r.reason} · 提交于 {fmtDateTime(r.createdAt)}
                        </p>
                      </div>
                      <Tag
                        tone={
                          r.status === "pending" ? "brand" : r.status === "approved" ? "ok" : "warn"
                        }
                      >
                        {stages[r.status]}
                      </Tag>
                      <div className="w-full text-xs text-ink-2">
                        {r.platform} · {r.note || "等待管理员审核，未签发证书或分配 IP。"}
                        {!waiting(r) && <Contact />}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </Card>
          )}
        </>
      )}

      <RenameDialog device={rename} onClose={() => setRename(null)} />
      <DownloadDialog device={download} onClose={() => setDownload(null)} />
      <ReissueDialog device={reissue} onClose={() => setReissue(null)} />
      <NewDeviceDialog open={newOpen} onClose={() => setNewOpen(false)} />
    </>
  );
}
