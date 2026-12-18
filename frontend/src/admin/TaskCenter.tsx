import { useAudit } from "../state/system";
import { useRouter } from "../lib/router";
import { MaintenanceAction } from "./pages/Maintenance";
import { Button } from "../ds/primitives";
import { useState } from "react";
import { ChevronLeft, ListChecks } from "lucide-react";
import { Drawer } from "../ds/overlay";
import { Tabs } from "../ds/primitives";
import { OpStatusTag } from "../ds/status";
import { OperationDetail, StepBar } from "../ds/task";
import { EmptyState } from "../ds/feedback";
import { TERMINAL, useOps, type Operation } from "../state/ops";
import { fmtDateTime, fmtRelative } from "../lib/format";

const attention = (o: Operation) =>
  [
    "failed",
    "rolled_back",
    "partially_failed",
    "manual_recovery_required",
    "rollback_running",
  ].includes(o.status);

export function OpRow({ op, onClick }: { op: Operation; onClick: () => void }) {
  return (
    <button
      onClick={onClick}
      className="w-full rounded-md border border-line bg-surface p-3 text-left transition-colors hover:border-brand-line hover:bg-subtle"
    >
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <p className="truncate text-sm font-medium text-ink">{op.title}</p>
          <p className="mt-0.5 truncate text-xs text-ink-3">
            <span className="font-mono">{op.id}</span> · {op.initiator} ·{" "}
            {fmtRelative(op.createdAt)}
          </p>
        </div>
        <OpStatusTag status={op.status} />
      </div>
      <div className="mt-2.5">
        <StepBar steps={op.steps} />
      </div>
    </button>
  );
}

export default function TaskCenter() {
  const { ops, centerOpen, setCenterOpen, openedId, openOp } = useOps();
  const [tab, setTab] = useState<"active" | "attention" | "all">("active");
  const [retry, setRetry] = useState("");
  const { navigate } = useRouter();
  const audit = useAudit().find((x) => x.operation === openedId);
  const opened = ops.find((o) => o.id === openedId);
  const active = ops.filter((o) => !TERMINAL.includes(o.status));
  const att = ops.filter(attention);
  const list = tab === "active" ? active : tab === "attention" ? att : ops;

  const close = () => {
    setRetry("");

    setCenterOpen(false);
    openOp(null);
  };

  return (
    <Drawer
      open={centerOpen || !!opened}
      onClose={close}
      width={600}
      title={
        opened ? (
          <span className="flex items-center gap-2">
            {centerOpen && (
              <button
                onClick={() => openOp(null)}
                className="-ml-1 rounded p-0.5 text-ink-3 hover:bg-unk-soft hover:text-ink"
                aria-label="返回任务列表"
              >
                <ChevronLeft className="size-4" />
              </button>
            )}
            {opened.title}
          </span>
        ) : (
          "任务中心"
        )
      }
      subtitle={
        opened ? (
          <span className="text-xs">演示数据 · 北京时间 {fmtDateTime(opened.createdAt, true)}</span>
        ) : (
          <span className="text-xs">
            长时间或高权限操作均以后台任务执行。提交成功仅表示已受理。
          </span>
        )
      }
    >
      {opened ? (
        <>
          <OperationDetail op={opened} />
          <div className="mt-5 space-y-3 border-t border-line pt-3">
            {audit ? (
              <>
                <Button
                  onClick={() => {
                    close();
                    navigate("/admin/system?request=" + encodeURIComponent(audit.request));
                  }}
                >
                  查看操作审计
                </Button>
                <p className="break-all text-xs text-ink-2">请求 ID · {audit.request}</p>
              </>
            ) : (
              <p className="text-xs text-ink-2">历史演示任务未关联请求记录。</p>
            )}
            {opened.parent && <Button onClick={() => openOp(opened.parent!)}>查看原任务</Button>}
            {opened.status === "failed" &&
              (opened.category === "备份" || opened.category === "重启") && (
                <>
                  <Button onClick={() => setRetry(opened.id)}>重新预检并重试</Button>
                  {retry === opened.id && (
                    <MaintenanceAction
                      key={opened.id}
                      kind={opened.category}
                      retry={opened}
                      close={() => setRetry("")}
                    />
                  )}
                </>
              )}
          </div>
        </>
      ) : (
        <>
          <Tabs
            className="mb-4"
            value={tab}
            onChange={setTab}
            tabs={[
              { key: "active", label: "进行中", count: active.length },
              { key: "attention", label: "需关注", count: att.length },
              { key: "all", label: "全部", count: ops.length },
            ]}
          />
          {list.length === 0 ? (
            <EmptyState
              icon={<ListChecks className="size-5" />}
              title="没有任务"
              desc="当前分类下暂无任务"
            />
          ) : (
            <div className="space-y-2">
              {list.map((o) => (
                <OpRow key={o.id} op={o} onClick={() => openOp(o.id)} />
              ))}
            </div>
          )}
        </>
      )}
    </Drawer>
  );
}
