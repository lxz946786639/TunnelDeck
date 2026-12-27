import { useEffect, useState } from "react";
import { ArrowLeft, ClipboardList, FileText, LoaderCircle } from "lucide-react";

import { myCertificateRequestDetail } from "../api/portal";
import type { ApiAuditEvent, ApiOperation } from "../api/types";
import { Button, Card, DescList } from "../ds/primitives";
import { Modal } from "../ds/overlay";
import { EmptyState, ErrorState, LoadingBlock, Banner } from "../ds/feedback";
import { Tag, OpStatusTag, opStatusMeta } from "../ds/status";
import { TaskSteps } from "../ds/task";
import { fmtDateTime, requestFailureMessage } from "../lib/format";
import type { OpStep } from "../state/ops";
import Contact from "./Contact";
import { usePortal, type PortalRequest } from "./store";
import { useSystemSettings } from "../state/systemSettings";

/** 申请展示状态：服务端推导（与凭据揭示解耦），此处只做中文映射。 */
const displayMeta: Record<
  string,
  { label: string; tone: "brand" | "warn" | "ok" | "bad" | "neutral"; spinning?: boolean }
> = {
  pending: { label: "待审核", tone: "brand" },
  approved: { label: "已批准", tone: "neutral" },
  issuing: { label: "签发中", tone: "brand", spinning: true },
  completed: { label: "已完成", tone: "ok" },
  issue_failed: { label: "签发失败", tone: "bad" },
  rejected: { label: "已拒绝", tone: "neutral" },
};

export function requestDisplayLabel(displayState: string) {
  return displayMeta[displayState]?.label ?? displayState;
}

export function requestKindLabel(kind: string) {
  if (kind === "new_certificate") return "新增证书";
  if (kind === "quick_temp") return "临时证书";
  return "证书重签";
}

function requestDisplayHint(r: PortalRequest) {
  switch (r.displayState) {
    case "pending":
      return "等待管理员审核，未签发证书或分配 IP。";
    case "approved":
      return "已批准，等待签发任务启动。";
    case "issuing":
      return "已批准，证书签发任务进行中。";
    case "completed":
      if (r.kind === "quick_temp" && r.reason.startsWith("临时证书命名规则迁移")) {
        return "临时证书已按新命名规则重建，请重新下载配置并查看凭据。";
      }
      return r.kind === "quick_temp"
        ? "临时证书签发完成，可在「我的证书」中随时查看凭据。"
        : "签发完成，可在「我的证书」中查看初始凭据。";
    case "issue_failed":
      return r.kind === "quick_temp"
        ? "临时证书签发失败，可在「我的证书」中删除后重新申请或联系管理员。"
        : "签发任务未成功，可在「我的证书」中申请重签、删除证书或联系管理员。";
    case "rejected":
      return "申请未通过，可修改后重新提交或联系管理员。";
    default:
      return "";
  }
}

/** 审计动作中文映射（申请处理记录时间线用）。 */
const auditActionLabels: Record<string, string> = {
  "certificate_request.submit": "提交申请",
  "certificate_request.approved": "管理员批准",
  "certificate_request.rejected": "管理员拒绝",
  "certificate_request.coverage_exception": "网段覆盖例外",
  "certificate_request.auto_issue_requested": "签发任务已创建",
  "certificate_request.auto_issue_failed": "签发任务创建失败",
  "certificate_request.password_revealed": "一次性凭据已读取",
  "certificate.temp_migration_completed": "临时证书命名迁移完成",
};

function auditActionLabel(action: string) {
  return auditActionLabels[action] ?? action;
}

function stepStatus(state: string): OpStep["status"] {
  switch (state) {
    case "running":
    case "claimed":
      return "running";
    case "succeeded":
    case "complete":
    case "completed":
      return "done";
    case "failed":
      return "failed";
    case "skipped":
      return "skipped";
    case "rolled_back":
      return "rolled_back";
    default:
      return "pending";
  }
}

type TimelineItem = {
  key: string;
  at: string;
  title: string;
  actor?: string;
  tag?: React.ReactNode;
  detail?: string;
  steps?: OpStep[];
  error?: string;
};

function buildTimeline(audits: ApiAuditEvent[], operations: ApiOperation[]): TimelineItem[] {
  const items: TimelineItem[] = [];
  for (const audit of audits) {
    items.push({
      key: "audit-" + audit.id,
      at: audit.created_at,
      title: auditActionLabel(audit.action),
      actor: audit.actor || undefined,
      detail:
        audit.result && audit.result !== "succeeded" && audit.result !== "accepted"
          ? "结果：" + audit.result
          : undefined,
    });
  }
  for (const op of operations) {
    const meta = opStatusMeta[op.state as keyof typeof opStatusMeta];
    items.push({
      key: "op-" + op.id,
      at: op.created_at,
      title:
        op.type === "certificate_issue"
          ? "证书签发任务"
          : op.type === "certificate_migrate_temp"
            ? "临时证书命名迁移"
            : "签发任务",
      tag: meta ? (
        <OpStatusTag status={op.state as keyof typeof opStatusMeta} />
      ) : (
        <Tag>{op.state}</Tag>
      ),
      steps: (op.steps ?? []).map((step) => ({
        name: step.name,
        status: stepStatus(step.state),
        at: step.finished_at ?? step.started_at,
        detail: step.detail,
      })),
      error: op.error_message || op.error_code || undefined,
    });
  }
  items.sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
  return items;
}

function RequestTimeline({ request }: { request: PortalRequest }) {
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [data, setData] = useState<{ audits: ApiAuditEvent[]; operations: ApiOperation[] } | null>(
    null,
  );

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError("");
    myCertificateRequestDetail(request.id)
      .then((detail) => {
        if (cancelled) return;
        setData({ audits: detail.audits ?? [], operations: detail.operations ?? [] });
      })
      .catch((cause) => {
        if (cancelled) return;
        setError(requestFailureMessage(cause, "处理记录读取失败"));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [request.id]);

  if (loading) return <LoadingBlock rows={4} />;
  if (error)
    return (
      <Banner tone="warn" title="处理记录读取失败">
        {error}
      </Banner>
    );
  const timeline = buildTimeline(data?.audits ?? [], data?.operations ?? []);
  if (!timeline.length) return <EmptyState compact title="暂无处理记录" />;
  return (
    <ol className="relative">
      {timeline.map((item, i) => (
        <li key={item.key} className="relative flex gap-3 pb-5 last:pb-0">
          {i < timeline.length - 1 && (
            <span className="absolute left-[7.5px] top-5 bottom-0 w-px bg-line" aria-hidden />
          )}
          <span className="relative z-10 mt-1 size-[15px] shrink-0 rounded-full border-2 border-brand bg-surface" />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <span className="text-sm font-medium text-ink">{item.title}</span>
              {item.tag}
              {item.actor && <span className="text-xs text-ink-3">操作人 {item.actor}</span>}
              <span className="ml-auto text-xs text-ink-3">{fmtDateTime(item.at)}</span>
            </div>
            {item.detail && <p className="mt-0.5 text-xs text-ink-2">{item.detail}</p>}
            {item.error && <p className="mt-0.5 text-xs text-bad">{item.error}</p>}
            {item.steps && item.steps.length > 0 && (
              <div className="mt-2 rounded-md border border-line bg-subtle px-3 py-2">
                <TaskSteps steps={item.steps} />
              </div>
            )}
          </div>
        </li>
      ))}
    </ol>
  );
}

/** 单条申请的详情内容：申请信息 + 处理记录时间线（原抽屉主体内容）。 */
function RequestDetail({ request }: { request: PortalRequest }) {
  const settings = useSystemSettings();
  return (
    <div className="space-y-5">
      <section>
        <h3 className="mb-2 text-sm font-semibold text-ink">申请信息</h3>
        <DescList
          items={[
            { label: "类型", value: requestKindLabel(request.kind) },
            { label: "平台", value: request.platform },
            { label: "申请理由", value: request.reason || "—" },
            {
              label: "有效期",
              value:
                request.kind === "quick_temp"
                  ? `${settings.temp_cert_validity_hours ?? 24} 小时`
                  : request.validityDays + " 天",
            },
            { label: "固定 IP", value: request.fixedIp || "动态分配" },
            {
              label: "申请网段",
              value: request.requestedRoutes?.length ? request.requestedRoutes.join("、") : "—",
            },
            {
              label: "密码方式",
              value:
                request.kind === "quick_temp"
                  ? "系统自动生成（不可修改）"
                  : request.vpnCredentialMode === "manual"
                    ? "手动设置"
                    : "自动生成",
            },
            { label: "提交时间", value: fmtDateTime(request.createdAt) },
            {
              label: "审核时间",
              value:
                request.status === "pending"
                  ? "待审核"
                  : request.reviewedAt
                    ? fmtDateTime(request.reviewedAt)
                    : "—",
            },
            {
              label: "当前状态",
              value: (
                <Tag tone={displayMeta[request.displayState]?.tone ?? "neutral"}>
                  {requestDisplayLabel(request.displayState)}
                </Tag>
              ),
            },
          ]}
        />
      </section>
      <section>
        <h3 className="mb-2 text-sm font-semibold text-ink">处理记录</h3>
        <RequestTimeline request={request} />
      </section>
    </div>
  );
}

/**
 * 「我的申请」弹窗：申请列表 + 处理记录在同一弹窗内切换视图。
 * 传入 certificateId 时只显示该证书相关的申请；恰有 1 条时打开即直接进入处理记录视图。
 */
export function MyRequestsDialog({
  open,
  onClose,
  certificateId,
}: {
  open: boolean;
  onClose: () => void;
  certificateId?: string;
}) {
  const { requests, stale, error, refresh } = usePortal();
  const settings = useSystemSettings();
  const scoped = certificateId
    ? requests.filter((r) => r.certificateId === certificateId)
    : requests;
  const [openId, setOpenId] = useState<string | null>(null);
  // 证书详情入口且恰有一条相关申请时，跳过列表直接显示处理记录。
  const [autoId, setAutoId] = useState<string | null>(null);
  useEffect(() => {
    if (!open) {
      setOpenId(null);
      setAutoId(null);
      return;
    }
    if (certificateId && scoped.length === 1) setAutoId(scoped[0].id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, certificateId]);

  const activeId = openId ?? (autoId && scoped.some((r) => r.id === autoId) ? autoId : null);
  const active = scoped.find((r) => r.id === activeId) ?? null;

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={active ? "申请处理记录" : certificateId ? "证书申请进度" : "我的申请"}
      desc={active ? active.certificateName : undefined}
      width={640}
      footer={
        active && certificateId === undefined ? (
          <Button icon={<ArrowLeft className="size-3.5" />} onClick={() => setOpenId(null)}>
            返回列表
          </Button>
        ) : undefined
      }
    >
      {!active ? (
        error && !stale ? (
          <ErrorState onRetry={() => void refresh()} />
        ) : stale ? (
          <LoadingBlock rows={4} />
        ) : !scoped.length ? (
          <EmptyState
            compact
            icon={<ClipboardList className="size-5" />}
            title="暂无申请"
            desc={
              certificateId
                ? "该证书暂无相关申请记录。"
                : "申请新增证书、重签或续期证书，提交后可在这里跟踪处理进度。"
            }
          />
        ) : (
          <ul className="space-y-3">
            {scoped.map((r) => {
              const meta = displayMeta[r.displayState] ?? {
                label: r.displayState,
                tone: "neutral" as const,
              };
              return (
                <li key={r.id}>
                  <Card className="p-4">
                    <div className="flex flex-wrap items-start justify-between gap-2">
                      <div className="min-w-0">
                        <p className="text-sm font-medium text-ink">
                          {requestKindLabel(r.kind)} · {r.certificateName}
                        </p>
                        <p className="mt-0.5 text-xs text-ink-3">
                          {r.platform} · 提交于 {fmtDateTime(r.createdAt)}
                        </p>
                        <p className="mt-1 text-xs text-ink-2">
                          有效期{" "}
                          {r.kind === "quick_temp"
                            ? `${settings.temp_cert_validity_hours ?? 24} 小时`
                            : `${r.validityDays} 天`}{" "}
                          · 固定 IP {r.fixedIp || "动态"} · 密码
                          {r.kind === "quick_temp"
                            ? "系统自动生成"
                            : r.vpnCredentialMode === "manual"
                              ? "手动设置"
                              : "自动生成"}
                        </p>
                        <p className="mt-1 text-xs text-ink-2">{requestDisplayHint(r)}</p>
                        {r.displayState !== "pending" && (
                          <p className="mt-1 text-xs text-ink-2">
                            有疑问？ <Contact />
                          </p>
                        )}
                      </div>
                      <div className="flex shrink-0 flex-col items-end gap-2">
                        <Tag
                          tone={meta.tone}
                          icon={
                            meta.spinning ? (
                              <LoaderCircle className="size-3.5 animate-spin" />
                            ) : undefined
                          }
                        >
                          {meta.label}
                        </Tag>
                        <Button
                          size="sm"
                          icon={<FileText className="size-3.5" />}
                          onClick={() => setOpenId(r.id)}
                        >
                          查看处理记录
                        </Button>
                      </div>
                    </div>
                  </Card>
                </li>
              );
            })}
          </ul>
        )
      ) : (
        <RequestDetail request={active} />
      )}
    </Modal>
  );
}
