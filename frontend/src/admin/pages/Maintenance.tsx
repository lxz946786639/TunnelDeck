import { useEffect, useState } from "react";
import { DatabaseBackup, Download, RotateCcw, ShieldCheck, Upload } from "lucide-react";
import {
  changeLock,
  TERMINAL,
  useOps,
  useRefreshOnOpsComplete,
  type Operation,
} from "../../state/ops";
import { Banner } from "../../ds/feedback";
import { Modal, ConfirmDialog } from "../../ds/overlay";
import { Card, CardHeader, Button, Field, DescList, Input } from "../../ds/primitives";
import { DataTable } from "../../ds/table";
import { Tag } from "../../ds/status";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import {
  listBackups,
  createOperation,
  verifyBackup,
  restoreBackup,
  uploadBackup,
  downloadBackup,
  restartServer,
} from "../../api/admin";
import type { ApiBackupRecord } from "../../api/types";

const components = [
  "PostgreSQL 数据库",
  "新 PKI",
  "CCD",
  "有效 OpenVPN 配置",
  "网络配置版本元数据",
];

const stateLabels: Record<string, string> = {
  running: "执行中",
  complete: "已完成",
  failed: "失败",
  restored: "已恢复",
};
const stateTone = (state: string) =>
  state === "complete"
    ? "ok"
    : state === "failed"
      ? "bad"
      : state === "restored"
        ? "brand"
        : "warn";

export function MaintenanceAction({
  kind,
  retry,
  close,
}: {
  kind: "备份" | "恢复" | "重启";
  retry?: Operation;
  close: () => void;
}) {
  const { ops, refresh } = useOps();
  const [confirmed, ask] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const blocked = changeLock(ops)
    ? "已有变更锁，需等待核验或人工处理。"
    : ops.some((o) => !TERMINAL.includes(o.status))
      ? "请等待其他任务完成。"
      : undefined;
  const submit = async () => {
    if (blocked || busy) return;
    setBusy(true);
    setError("");
    try {
      if (kind === "重启") {
        await restartServer();
      } else {
        await createOperation({ type: "backup_create", target_type: "system" });
      }
      await refresh();
      close();
    } catch (cause) {
      setError(requestFailureMessage(cause, "任务创建失败"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <Modal
        open
        title={(retry ? "重试 · " : "") + kind}
        onClose={close}
        footer={
          <>
            <Button onClick={close}>取消</Button>
            <Button variant="primary" loading={busy} disabled={!!blocked} onClick={() => ask(true)}>
              提交{kind}任务
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Banner tone="neutral">
            {kind === "备份"
              ? "创建一致性备份：打包 PostgreSQL、PKI、CCD 与有效配置，加密归档并计算 SHA-256。"
              : kind === "恢复"
                ? "从归档恢复：执行前校验摘要与清单，需二次确认。"
                : "受控重启 OpenVPN 服务，重启后自动对账与健康检查。"}
          </Banner>
          {blocked && <Banner tone="warn">{blocked}</Banner>}
          {error && <Banner tone="bad">{error}</Banner>}
        </div>
      </Modal>
      <ConfirmDialog
        open={confirmed}
        blocked={blocked}
        spec={{
          title: "确认" + kind,
          target: kind === "重启" ? "OpenVPN 服务" : "一致性备份",
          impact:
            kind === "备份"
              ? ["锁定变更，建立一致快照并校验加密归档。"]
              : kind === "恢复"
                ? [
                    "先保护当前状态，再覆盖数据库、新 PKI、CCD 和配置。",
                    "任一步失败即停止，并保留变更锁转人工恢复。",
                  ]
                : ["服务恢复后还需通过健康与采集检查。"],
          interruption:
            kind === "备份"
              ? "备份期间暂不能提交其他变更。"
              : "当前会话可能中断，客户端可能需要重新连接。",
          danger: kind !== "备份",
          confirmLabel: "提交" + kind + "任务",
        }}
        onConfirm={submit}
        onCancel={() => ask(false)}
      />
    </>
  );
}

export default function Backups() {
  const { ops, openOp } = useOps();
  const [records, setRecords] = useState<ApiBackupRecord[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [detail, view] = useState<ApiBackupRecord>();
  const [action, act] = useState<ApiBackupRecord | "备份">();
  const [verifying, setVerifying] = useState(false);
  const [restoreOpen, setRestoreOpen] = useState(false);
  const [restoreText, setRestoreText] = useState("");
  const [uploadFile, setUploadFile] = useState<File | null>(null);
  const [uploadSha, setUploadSha] = useState("");

  const load = async () => {
    setLoading(true);
    try {
      const result = await listBackups();
      setRecords(result.items);
      setError("");
    } catch (cause) {
      setError(requestFailureMessage(cause, "备份记录读取失败"));
    } finally {
      setLoading(false);
    }
  };
  useRefreshOnOpsComplete(() => load());
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ops]);

  const doVerify = async (record: ApiBackupRecord) => {
    setVerifying(true);
    try {
      await verifyBackup(record.id);
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "校验失败"));
    } finally {
      setVerifying(false);
    }
  };
  const doDownload = async (record: ApiBackupRecord) => {
    try {
      const blob = await downloadBackup(record.id);
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = "tunneldeck-backup-" + record.id + ".tar.gz";
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (cause) {
      setError(requestFailureMessage(cause, "下载失败"));
    }
  };
  const doRestore = async (record: ApiBackupRecord) => {
    try {
      await restoreBackup(record.id, true);
      setRestoreOpen(false);
      setRestoreText("");
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "恢复任务创建失败"));
    }
  };
  const doUpload = async () => {
    if (!uploadFile || !uploadSha.trim()) return;
    try {
      await uploadBackup(uploadFile, uploadSha.trim());
      setUploadFile(null);
      setUploadSha("");
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "上传失败"));
    }
  };

  return (
    <>
      <Banner tone="neutral">
        备份保留期限在「系统管理 →
        全局策略」中配置。仅展示脱敏元数据；下载与恢复均需二次确认并记录审计。
      </Banner>
      {error && (
        <Banner tone="bad" title="备份操作失败" className="mb-4">
          {error}
        </Banner>
      )}
      <Card>
        <CardHeader
          title="备份记录"
          extra={
            <div className="flex gap-2">
              <Button icon={<Upload size={15} />} onClick={() => setRestoreOpen(true)}>
                上传归档恢复
              </Button>
              <Button
                variant="primary"
                icon={<DatabaseBackup size={15} />}
                onClick={() => act("备份")}
              >
                执行备份
              </Button>
            </div>
          }
        />
        <DataTable
          rows={records}
          rowKey={(a) => a.id}
          state={loading ? "loading" : "ready"}
          onRetry={() => void load()}
          pageSize={10}
          columns={[
            {
              key: "id",
              title: "归档编号",
              render: (a) => (
                <button className="text-brand" onClick={() => view(a)}>
                  {a.id}
                </button>
              ),
            },
            {
              key: "at",
              title: "生成时间",
              sortValue: (a) => a.created_at,
              render: (a) => fmtDateTime(a.created_at),
            },
            {
              key: "components",
              title: "组件",
              render: (a) => {
                const list = Array.isArray(a.components) ? a.components : [];
                return list.length ? list.length + " 项" : "—";
              },
            },
            {
              key: "sha",
              title: "SHA-256",
              render: (a) => (
                <span className="font-mono text-xs">
                  {a.sha256 ? a.sha256.slice(0, 16) + "…" : "—"}
                </span>
              ),
            },
            { key: "enc", title: "加密", render: (a) => (a.encrypted ? "已加密" : "未加密") },
            {
              key: "state",
              title: "状态",
              render: (a) => <Tag tone={stateTone(a.state)}>{stateLabels[a.state] ?? a.state}</Tag>,
            },
            {
              key: "act",
              title: "操作",
              render: (a) => (
                <div className="flex flex-wrap gap-2">
                  <Button
                    size="sm"
                    icon={<ShieldCheck size={14} />}
                    loading={verifying}
                    onClick={() => doVerify(a)}
                  >
                    校验
                  </Button>
                  <Button size="sm" icon={<Download size={14} />} onClick={() => doDownload(a)}>
                    下载
                  </Button>
                  <Button size="sm" icon={<RotateCcw size={14} />} onClick={() => act(a)}>
                    恢复
                  </Button>
                </div>
              ),
            },
          ]}
        />
      </Card>
      {detail && (
        <Modal open title={"归档清单 · " + detail.id} onClose={() => view(undefined)}>
          <DescList
            items={[
              { label: "归档编号", value: detail.id },
              { label: "生成时间", value: fmtDateTime(detail.created_at, true) },
              { label: "SHA-256", value: detail.sha256 },
              { label: "加密", value: detail.encrypted ? "是" : "否" },
              { label: "状态", value: stateLabels[detail.state] ?? detail.state },
              ...components.map((label) => ({
                label,
                value:
                  Array.isArray(detail.components) && detail.components.includes(label)
                    ? "已归档"
                    : "—",
              })),
            ]}
          />
        </Modal>
      )}
      {action && action !== "备份" && (
        <Modal
          open
          title={"恢复归档 · " + action.id}
          onClose={() => act(undefined)}
          footer={
            <>
              <Button onClick={() => act(undefined)}>取消</Button>
              <Button
                variant="primary"
                disabled={restoreText !== action.id}
                onClick={() => doRestore(action)}
              >
                确认恢复
              </Button>
            </>
          }
        >
          <div className="space-y-4">
            <Banner tone="bad" title="恢复将覆盖当前数据">
              先保护当前状态，再覆盖数据库、PKI、CCD 与配置。任一步失败即停止并转人工恢复。
            </Banner>
            <Field label="输入归档编号以确认" required>
              <Input
                value={restoreText}
                onChange={(e) => setRestoreText(e.target.value)}
                placeholder={action.id}
              />
            </Field>
          </div>
        </Modal>
      )}
      {action === "备份" && <MaintenanceAction kind="备份" close={() => act(undefined)} />}
      <Modal
        open={restoreOpen}
        title="上传归档恢复"
        onClose={() => setRestoreOpen(false)}
        footer={
          <>
            <Button onClick={() => setRestoreOpen(false)}>取消</Button>
            <Button
              variant="primary"
              disabled={!uploadFile || !uploadSha.trim()}
              onClick={doUpload}
            >
              上传并创建恢复任务
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Banner tone="warn">
            上传外部归档前必须提供其 SHA-256 摘要；系统会先校验摘要与清单，再创建恢复任务。
          </Banner>
          <Field label="归档文件" required>
            <Input type="file" onChange={(e) => setUploadFile(e.target.files?.[0] ?? null)} />
          </Field>
          <Field label="SHA-256 摘要" required>
            <Input
              value={uploadSha}
              onChange={(e) => setUploadSha(e.target.value)}
              placeholder="64 位十六进制"
              className="font-mono"
            />
          </Field>
        </div>
      </Modal>
    </>
  );
}
