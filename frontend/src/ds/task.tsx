import {
  CircleCheck,
  CircleDashed,
  CircleX,
  LoaderCircle,
  MinusCircle,
  RotateCcw,
} from "lucide-react";
import { cx } from "./cx";
import { fmtDateTime } from "../lib/format";
import type { Operation, OpItem, OpStep } from "../state/ops";
import { Banner } from "./feedback";
import { DescList, Mono } from "./primitives";
import { OpStatusTag, Tag } from "./status";

const stepIcon = (s: OpStep) => {
  switch (s.status) {
    case "done":
      return s.rollback ? (
        <RotateCcw className="size-4 text-warn" />
      ) : (
        <CircleCheck className="size-4 text-ok" />
      );
    case "running":
      return <LoaderCircle className="size-4 animate-spin text-brand" />;
    case "failed":
      return <CircleX className="size-4 text-bad" />;
    case "skipped":
      return <MinusCircle className="size-4 text-ink-3" />;
    case "rolled_back":
      return <RotateCcw className="size-4 text-warn" />;
    default:
      return <CircleDashed className="size-4 text-ink-3" />;
  }
};
const stepLabel: Record<OpStep["status"], string> = {
  pending: "等待",
  running: "进行中",
  done: "完成",
  failed: "失败",
  skipped: "跳过",
  rolled_back: "已回滚",
};

/** 分步进度：竖向时间线，每步有图标 + 文字状态 + 时间。 */
export function TaskSteps({ steps }: { steps: OpStep[] }) {
  return (
    <ol className="relative">
      {steps.map((s, i) => (
        <li key={i} className="relative flex gap-3 pb-4 last:pb-0">
          {i < steps.length - 1 && (
            <span
              className={cx(
                "absolute left-[7.5px] top-5 bottom-0 w-px",
                s.status === "done" ? "bg-ok-line" : "bg-line",
              )}
              aria-hidden
            />
          )}
          <span className="relative z-10 mt-0.5 bg-surface">{stepIcon(s)}</span>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-x-2">
              <span className={cx("text-sm", s.status === "pending" ? "text-ink-3" : "text-ink")}>
                {s.rollback && <span className="mr-1 text-warn">[回滚]</span>}
                {s.name}
              </span>
              <span
                className={cx(
                  "text-xs",
                  s.status === "failed"
                    ? "text-bad"
                    : s.status === "running"
                      ? "text-brand"
                      : "text-ink-3",
                )}
              >
                {stepLabel[s.status]}
              </span>
              {s.at && s.status !== "pending" && (
                <span className="ml-auto text-xs text-ink-3">{fmtDateTime(s.at, true)}</span>
              )}
            </div>
            {s.detail && (
              <p
                className={cx("mt-0.5 text-xs", s.status === "failed" ? "text-bad" : "text-ink-2")}
              >
                {s.detail}
              </p>
            )}
          </div>
        </li>
      ))}
    </ol>
  );
}

export function StepBar({ steps }: { steps: OpStep[] }) {
  const main = steps.filter((s) => !s.rollback);
  const doneN = main.filter((s) => s.status === "done").length;
  return (
    <div className="flex items-center gap-2">
      <div className="flex flex-1 gap-0.5">
        {main.map((s, i) => (
          <span
            key={i}
            className={cx(
              "h-1.5 flex-1 rounded-full",
              s.status === "done" && "bg-ok",
              s.status === "running" && "animate-shimmer bg-brand",
              s.status === "failed" && "bg-bad",
              (s.status === "pending" || s.status === "skipped") && "bg-line",
            )}
          />
        ))}
      </div>
      <span className="shrink-0 text-xs tabular-nums text-ink-3">
        {doneN}/{main.length}
      </span>
    </div>
  );
}

const itemTone = {
  pending: "neutral",
  running: "brand",
  succeeded: "ok",
  failed: "bad",
  skipped: "unk",
} as const;
const itemLabel = {
  pending: "等待",
  running: "处理中",
  succeeded: "成功",
  failed: "失败",
  skipped: "跳过",
};

export function TaskItems({ items }: { items: OpItem[] }) {
  const ok = items.filter((i) => i.status === "succeeded").length;
  const bad = items.filter((i) => i.status === "failed").length;
  return (
    <div>
      <p className="mb-2 text-xs text-ink-2">
        共 {items.length} 项 · <span className="text-ok">成功 {ok}</span> ·{" "}
        <span className="text-bad">失败 {bad}</span> · 未完成 {items.length - ok - bad}
      </p>
      <ul className="divide-y divide-line rounded-md border border-line">
        {items.map((it, i) => (
          <li key={i} className="flex items-start justify-between gap-3 px-3 py-2">
            <div className="min-w-0">
              <p className="text-sm text-ink">{it.target}</p>
              {it.message && <p className="mt-0.5 text-xs text-ink-2">{it.message}</p>}
            </div>
            <Tag
              tone={itemTone[it.status]}
              icon={
                it.status === "running" ? (
                  <LoaderCircle className="size-3.5 animate-spin" />
                ) : undefined
              }
            >
              {itemLabel[it.status]}
            </Tag>
          </li>
        ))}
      </ul>
    </div>
  );
}

export function OperationDetail({ op }: { op: Operation }) {
  return (
    <div className="space-y-5">
      {op.status === "queued" && (
        <Banner tone="info" title="任务已受理，正在排队">
          受理不代表已生效。请以任务最终状态和核验结果为准。
        </Banner>
      )}
      {op.status === "running" && (
        <Banner tone="info" title="任务执行中">
          各步骤完成并通过核验前，变更不应视为已生效。
        </Banner>
      )}
      {op.status === "failed" && (
        <Banner tone="bad" title="任务失败">
          请核对失败步骤与最新状态，未完成的操作不能视为已生效。
        </Banner>
      )}
      {op.status === "partially_failed" && (
        <Banner tone="warn" title="任务部分失败">
          部分项目已成功，部分失败。请查看下方逐项结果，仅对失败项重新处理。
        </Banner>
      )}
      {op.status === "rollback_running" && (
        <Banner tone="warn" title="核验未通过，正在自动回滚">
          回滚完成并核验前，服务状态可能不稳定。
        </Banner>
      )}
      {op.status === "rolled_back" && (
        <Banner tone="warn" title="已回滚">
          变更未生效，系统已恢复至上一版本并通过核验。
        </Banner>
      )}
      {op.status === "manual_recovery_required" && (
        <Banner tone="bad" title="需要人工恢复">
          {op.category === "恢复"
            ? "恢复在失败步骤停止，后续步骤已跳过。保留保护快照和变更锁，需人工检查后再决定下一步。"
            : "自动回滚未通过核验，系统已停止自动处理。请按运维手册现场检查服务。"}
        </Banner>
      )}
      {op.summary && (
        <div className="rounded-md border border-line bg-subtle px-3 py-2.5">
          <p className="text-xs text-ink-3">任务说明</p>
          <p className="mt-1 text-sm leading-relaxed text-ink">{op.summary}</p>
        </div>
      )}
      <DescList
        items={[
          { label: "任务编号", value: <Mono>{op.id}</Mono> },
          { label: "状态", value: <OpStatusTag status={op.status} showCode /> },
          { label: "类别", value: op.category },
          { label: "重试次数", value: op.attempts },
          {
            label: "错误代码",
            value: op.steps.some((s) => s.status === "failed")
              ? op.steps
                  .filter((s) => s.status === "failed")
                  .map(
                    (s) =>
                      s.detail?.match(/E-[A-Z-]+/)?.[0] ?? (op.items ? "E-PARTIAL" : "E-VERIFY"),
                  )
                  .join(" / ")
              : "—",
          },
          {
            label: "恢复建议",
            value:
              op.status === "manual_recovery_required"
                ? "需人工恢复，禁止自动重试"
                : op.status === "failed" && ["备份", "重启"].includes(op.category)
                  ? "可重试：复查服务健康和变更锁后重新提交"
                  : op.status === "partially_failed"
                    ? "仅复查并处理失败项"
                    : op.status === "rolled_back"
                      ? "检查配置差异后重新预检"
                      : op.status === "failed"
                        ? "重新核对目标与最新状态"
                        : op.status === "succeeded"
                          ? "无需操作"
                          : "等待最终核验结果",
          },
          { label: "目标", value: op.target },
          { label: "发起人", value: op.initiator || "系统自动" },
          { label: "创建时间", value: fmtDateTime(op.createdAt, true) },
          { label: "最后更新", value: fmtDateTime(op.updatedAt, true) },
        ]}
      />
      <div>
        <h3 className="mb-2 text-sm font-semibold text-ink">执行步骤</h3>
        <TaskSteps steps={op.steps} />
      </div>
      {op.items && (
        <div>
          <h3 className="mb-2 text-sm font-semibold text-ink">逐项结果</h3>
          <TaskItems items={op.items} />
        </div>
      )}
    </div>
  );
}
