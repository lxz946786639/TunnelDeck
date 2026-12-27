import { useEffect, useState } from "react";
import { History } from "lucide-react";
import { Tag, OpStatusTag, opStatusMeta } from "../ds/status";
import { EmptyState, Banner, LoadingBlock } from "../ds/feedback";
import { Button } from "../ds/primitives";
import { Modal } from "../ds/overlay";
import { TaskSteps } from "../ds/task";
import { fmtDateTime } from "../lib/format";
import type { ApiCertificateTimeline } from "../api/types";
import type { OpStep } from "../state/ops";

/** 审计动作中文映射（证书生命周期时间线用）。 */
const auditActionLabels: Record<string, string> = {
  "certificate_request.submit": "提交申请",
  "certificate_request.approved": "管理员批准",
  "certificate_request.rejected": "管理员拒绝",
  "certificate_request.coverage_exception": "网段覆盖例外",
  "certificate_request.auto_issue_requested": "签发任务已创建",
  "certificate_request.auto_issue_failed": "签发任务创建失败",
  "certificate_request.password_revealed": "一次性凭据已读取",
  "certificate.issued": "证书签发完成",
  "certificate.renewed": "证书续期完成",
  "certificate.rotated": "证书轮换完成",
  "certificate.revoked": "证书已吊销",
  "certificate.deleted": "证书已删除",
  "certificate.config_not_ready": "证书配置未就绪",
  "certificate.issue_requested": "签发任务已提交",
  "certificate.revoke_requested": "吊销任务已提交",
  "certificate.delete_requested": "删除任务已提交",
  "certificate.profile_download": "下载配置",
  "certificate.profile_download_admin": "管理员下载配置",
  "certificate.update_profile": "更新证书资料",
  "certificate.vpn_credential_password_changed": "VPN 密码已修改",
  "certificate.vpn_credential_initial_revealed": "初始密码已读取",
  "certificate.vpn_credential_unlocked": "凭据已解锁",
  "certificate.crl_published": "CRL 已发布",
  "certificate.temp_migration_completed": "临时证书命名迁移完成",
};

function auditActionLabel(action: string) {
  return auditActionLabels[action] ?? action;
}

/** 签发任务类型中文映射。 */
const operationLabels: Record<string, string> = {
  certificate_issue: "证书签发任务",
  certificate_migrate_temp: "临时证书命名迁移",
  certificate_renew: "证书续期任务",
  certificate_rotate: "证书轮换任务",
  certificate_revoke: "证书吊销任务",
  certificate_delete: "证书删除任务",
};

/** 证书版本用途中文映射（签发来源）。 */
const purposeLabels: Record<string, string> = {
  issue: "签发",
  renew: "续期",
  rotate: "轮换",
  reissue: "重签",
  recovery: "恢复",
  temp_migration: "命名迁移",
};

function purposeLabel(purpose?: string) {
  if (!purpose) return "";
  return purposeLabels[purpose] ?? purpose;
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
  note?: string;
  steps?: OpStep[];
  error?: string;
};

function buildTimeline(data: ApiCertificateTimeline | null): TimelineItem[] {
  if (!data) return [];
  const items: TimelineItem[] = [];
  items.push({
    key: "certificate-created",
    at: data.certificate.created_at,
    title: "证书创建",
    detail: "证书记录创建，等待签发或审批",
  });
  for (const request of data.requests) {
    const kind = request.kind === "reissue" ? "重签" : "新增";
    items.push({
      key: "request-" + request.id,
      at: request.created_at,
      title: kind + "申请提交",
      detail:
        "证书名 " +
        request.certificate_name +
        " · 平台 " +
        request.platform +
        (request.reason ? " · 理由 " + request.reason : ""),
      note: request.review_note ? "审批信息：" + request.review_note : undefined,
    });
    if (request.reviewed_at) {
      const state = request.display_state || request.state;
      items.push({
        key: "review-" + request.id,
        at: request.reviewed_at,
        title: request.state === "rejected" ? "申请被拒绝" : "申请通过",
        tag: (
          <Tag tone={request.state === "rejected" ? "unk" : "ok"}>
            {request.state === "rejected" ? "已拒绝" : "已通过"}
          </Tag>
        ),
        note: request.review_note ? "审批信息：" + request.review_note : undefined,
        detail: state === "completed" ? "签发完成" : undefined,
      });
    }
  }
  for (const version of data.versions) {
    if (!version.issued_at) continue;
    const purpose = purposeLabel(version.purpose);
    items.push({
      key: "version-" + version.id,
      at: version.issued_at,
      title: purpose ? "证书" + purpose + "完成" : "证书签发完成",
      detail:
        (version.common_name ? "CN " + version.common_name : "") +
        (version.not_after ? " · 到期 " + fmtDateTime(version.not_after) : ""),
    });
    if (version.revoked_at) {
      items.push({
        key: "version-revoked-" + version.id,
        at: version.revoked_at,
        title: "证书已吊销",
        tag: <Tag tone="unk">已吊销</Tag>,
        detail: version.common_name ? "CN " + version.common_name : undefined,
      });
    }
  }
  for (const audit of data.audits) {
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
  for (const op of data.operations) {
    const meta = opStatusMeta[op.state as keyof typeof opStatusMeta];
    items.push({
      key: "op-" + op.id,
      at: op.created_at,
      title: operationLabels[op.type] ?? "证书任务",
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

/** 证书生命周期时间线：创建 / 申请与审批（含审批信息）/ 签发版本 / 吊销 / 任务。 */
export function CertificateTimeline({
  data,
  loading,
  error,
  onRetry,
}: {
  data: ApiCertificateTimeline | null;
  loading?: boolean;
  error?: string;
  onRetry?: () => void;
}) {
  if (loading) return <LoadingBlock rows={4} />;
  if (error)
    return (
      <Banner
        tone="warn"
        title="时间线读取失败"
        action={
          onRetry ? (
            <button className="text-xs text-brand hover:underline" onClick={onRetry}>
              重试
            </button>
          ) : undefined
        }
      >
        {error}
      </Banner>
    );
  const timeline = buildTimeline(data);
  if (!timeline.length) return <EmptyState compact title="暂无生命周期记录" />;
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
            {item.note && <p className="mt-0.5 text-xs text-ink-2">{item.note}</p>}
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

/** 生命周期时间线入口：按钮 + 弹窗（管理端与门户共用），不占用页面布局。 */
export function CertificateTimelineCard({
  title = "生命周期时间线",
  load,
  label = "查看时间线",
}: {
  title?: string;
  load: (signal: AbortSignal) => Promise<ApiCertificateTimeline>;
  label?: string;
}) {
  const [open, setOpen] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [data, setData] = useState<ApiCertificateTimeline | null>(null);
  const [reloadKey, setReloadKey] = useState(0);
  // 仅在弹窗打开或重试时拉取；关闭后再次打开重新拉取最新数据。
  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    const controller = new AbortController();
    setLoading(true);
    setError("");
    load(controller.signal)
      .then((result) => {
        if (cancelled) return;
        setData(result);
      })
      .catch((cause: unknown) => {
        if (cancelled) return;
        setError(cause instanceof Error ? cause.message : "时间线读取失败");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
      controller.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, reloadKey]);
  return (
    <>
      <Button size="sm" icon={<History size={14} />} onClick={() => setOpen(true)}>
        {label}
      </Button>
      <Modal open={open} onClose={() => setOpen(false)} title={title} width={560}>
        <CertificateTimeline
          data={data}
          loading={loading}
          error={error}
          onRetry={() => setReloadKey((k) => k + 1)}
        />
      </Modal>
    </>
  );
}
