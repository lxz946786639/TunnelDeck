import { useEffect, useState } from "react";
import { RotateCcw, Server, Undo2 } from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
  Field,
  Input,
  PageHeader,
  Select,
} from "../../ds/primitives";
import { Banner } from "../../ds/feedback";
import { Modal, ConfirmDialog } from "../../ds/overlay";
import { Tag } from "../../ds/status";
import { DataTable } from "../../ds/table";
import { useOps, useRefreshOnOpsComplete } from "../../state/ops";
import { fmtDateTime } from "../../lib/format";
import {
  listServerConfigRevisions,
  getServerConfigDefaults,
  previewServerConfig,
  applyServerConfig,
  rollbackServerConfig,
  type ApiServerConfigRevision,
} from "../../api/admin";

type ServiceField = {
  key: string;
  label: string;
  kind: "select" | "number" | "text" | "bool";
  options?: string[];
  hint?: string;
  restart?: boolean;
  impact?: string;
  critical?: boolean;
};

const serviceFields: ServiceField[] = [
  { key: "protocol", label: "监听协议", kind: "select", options: ["udp", "tcp"], restart: true, impact: "修改后已签发客户端的 .ovpn 配置将失效，需重新下载", critical: true },
  { key: "port", label: "监听端口", kind: "number", hint: "容器内部端口（宿主机映射：11194）", restart: true, impact: "修改后客户端连接地址变更，已签发 .ovpn 需重新下载", critical: true },
  { key: "cipher", label: "加密套件", kind: "select", options: ["AES-256-GCM", "AES-128-GCM"], restart: true, impact: "修改后客户端与服务端加密套件不匹配，握手将失败", critical: true },
  { key: "topology", label: "拓扑", kind: "select", options: ["subnet", "net30", "p2p"], restart: true, impact: "修改后客户端 IP 分配方式变更，可能导致路由异常", critical: true },
  { key: "keepalive", label: "Keepalive（如 10 60）", kind: "text", hint: "间隔与超时（秒）", restart: true, impact: "仅影响服务端心跳检测，不影响客户端连接" },
  { key: "persist_key", label: "持久化本地端口", kind: "bool", restart: true, impact: "仅影响服务端进程行为，不影响客户端" },
  { key: "max_clients", label: "客户端上限", kind: "number", hint: "≥1", restart: true, impact: "限制并发连接数，不影响已有客户端" },
  { key: "log", label: "日志级别", kind: "select", options: ["level0", "level3", "level5"], restart: false, impact: "仅影响日志输出级别" },
  { key: "status", label: "状态版本", kind: "select", options: ["1", "3"], restart: false, impact: "仅影响状态文件输出频率" },
  { key: "duplicate_cn", label: "允许重复 CN", kind: "bool", restart: true, impact: "允许重复 CN 可能导致证书混淆，存在安全风险" },
];

export default function ServiceConfig() {
  const { refresh } = useOps();
  const [revisions, setRevisions] = useState<ApiServerConfigRevision[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [preview, setPreview] = useState<{ revision_id: string; values: Record<string, unknown> } | null>(null);
  const [applyId, setApplyId] = useState("");
  const [confirmApply, setConfirmApply] = useState(false);
  const [confirmRollback, setConfirmRollback] = useState(false);
  const [confirmRestore, setConfirmRestore] = useState(false);
  const [restoredDefaults, setRestoredDefaults] = useState<Record<string, string> | null>(null);

  const latest = revisions.find((r) => r.state === "applied") ?? revisions[0];

  const load = async () => {
    setLoading(true);
    setError("");
    try {
      const result = await listServerConfigRevisions();
      setRevisions(result.items);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "配置版本读取失败");
    } finally {
      setLoading(false);
    }
  };
  useRefreshOnOpsComplete(() => load());
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const currentValues: Record<string, string> = {};
  const raw = (latest?.values ?? {}) as Record<string, unknown>;
  for (const f of serviceFields) {
    const v = raw[f.key];
    if (typeof v === "boolean") currentValues[f.key] = v ? "true" : "false";
    else if (v !== undefined && v !== null) currentValues[f.key] = String(v);
  }

  const edit = (key: string, value: string) => setValues((prev) => ({ ...prev, [key]: value }));

  const toTyped = (map: Record<string, string>): Record<string, unknown> => {
    const out: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(map)) {
      const field = serviceFields.find((f) => f.key === k);
      if (!field) continue;
      if (field.kind === "number") out[k] = Number(v);
      else if (field.kind === "bool") out[k] = v === "true";
      else out[k] = v;
    }
    return out;
  };

  const doPreview = async () => {
    setBusy(true);
    setError("");
    setPreview(null);
    try {
      const typed = toTyped({ ...currentValues, ...values, ...(restoredDefaults ?? {}) });
      const result = await previewServerConfig(typed);
      setPreview({ revision_id: result.revision_id, values: typed });
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "配置预检失败");
    } finally {
      setBusy(false);
    }
  };

  const doApply = async (id: string) => {
    setBusy(true);
    setError("");
    try {
      await applyServerConfig(id);
      await refresh();
      setConfirmApply(false);
      setApplyId("");
      setPreview(null);
      setValues({});
      setRestoredDefaults(null);
      await load();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "应用任务创建失败");
    } finally {
      setBusy(false);
    }
  };

  const doRollback = async () => {
    setBusy(true);
    setError("");
    try {
      await rollbackServerConfig();
      await refresh();
      setConfirmRollback(false);
      setRestoredDefaults(null);
      await load();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "回滚任务创建失败");
    } finally {
      setBusy(false);
    }
  };

  // 恢复系统推荐默认值：从后端 /server/config/defaults 读取 server.conf 模板
  // 解析出的推荐参数，覆盖表单草稿并自动进入预检流程。与"当前生效版本"无关，
  // 也不同于"回滚到上一版本"。
  const doRestoreDefaults = async () => {
    setBusy(true);
    setError("");
    setConfirmRestore(false);
    try {
      const result = await getServerConfigDefaults();
      const next: Record<string, string> = {};
      for (const f of serviceFields) {
        const v = result.values[f.key];
        if (typeof v === "boolean") next[f.key] = v ? "true" : "false";
        else if (v !== undefined && v !== null) next[f.key] = String(v);
      }
      setValues(next);
      setRestoredDefaults(next);
      setPreview(null);
      await doPreview();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "推荐默认值读取失败");
    } finally {
      setBusy(false);
    }
  };

  const effectiveValues = { ...currentValues, ...(restoredDefaults ?? {}), ...values };
  const changedKeys = serviceFields
    .map((f) => f.key)
    .filter((k) => effectiveValues[k] !== (currentValues[k] ?? ""));

  return (
    <div className="space-y-4">
      <PageHeader
        title="服务配置"
        desc="OpenVPN 服务参数的版本化配置与变更流程"
      />
      {error && <Banner tone="bad">{error}</Banner>}
      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader
            title="服务参数"
            desc="结构化编辑，不提供原始指令或路径输入；修改需预检后应用"
            extra={
              <div className="flex gap-2">
                <Button
                  size="sm"
                  icon={<Undo2 size={14} />}
                  disabled={changedKeys.length === 0 && restoredDefaults === null}
                  onClick={() => setConfirmRestore(true)}
                >
                  恢复默认值
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  icon={<Server size={14} />}
                  loading={busy}
                  disabled={changedKeys.length === 0}
                  onClick={() => void doPreview()}
                >
                  预检并生成版本
                </Button>
              </div>
            }
          />
          <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
            {serviceFields.map((f) => (
              <Field key={f.key} label={f.label} hint={f.hint}>
                {f.kind === "select" || f.kind === "bool" ? (
                  <Select
                    value={values[f.key] ?? currentValues[f.key] ?? ""}
                    onChange={(e) => edit(f.key, e.target.value)}
                  >
                    <option value="">未设置</option>
                    {f.kind === "bool" ? (
                      <>
                        <option value="true">开启</option>
                        <option value="false">关闭</option>
                      </>
                    ) : (
                      f.options?.map((o) => (
                        <option key={o} value={o}>
                          {o}
                        </option>
                      ))
                    )}
                  </Select>
                ) : (
                  <Input
                    value={values[f.key] ?? currentValues[f.key] ?? ""}
                    onChange={(e) => edit(f.key, e.target.value)}
                  />
                )}
                {f.impact && (
                  <p className={`mt-1 text-xs ${f.critical ? "text-bad" : "text-ink-3"}`}>
                    {f.critical && "⚠️ "}{f.impact}
                  </p>
                )}
              </Field>
            ))}
          </div>
          {changedKeys.length > 0 && (
            <div className="border-t border-line px-4 py-3 text-sm text-ink-2">
              已修改 {changedKeys.length} 项：{changedKeys.join("、")}
            </div>
          )}
          {preview && (
            <div className="border-t border-line px-4 py-3">
              <Banner tone="ok" title="预检通过，已生成配置版本">
                新版本已登记（草稿），确认后将创建应用任务。
                {serviceFields.some((f) => f.restart && changedKeys.includes(f.key))
                  ? "本次修改包含需要重启服务的参数，应用后建议执行受控重启。"
                  : ""}
              </Banner>
              {changedKeys.some((k) => serviceFields.find((f) => f.key === k)?.critical) && (
                <Banner tone="warn" title="⚠️ 包含影响客户端连接的关键参数">
                  <ul className="list-disc pl-5 mt-2 space-y-1">
                    {changedKeys
                      .map((k) => serviceFields.find((f) => f.key === k))
                      .filter((f): f is ServiceField => Boolean(f?.critical))
                      .map((f) => (
                        <li key={f.key}>
                          <strong>{f.label}</strong>：{f.impact}
                        </li>
                      ))}
                  </ul>
                  <p className="mt-2 text-sm">
                    应用后需要重新签发或下载客户端配置才能恢复连接。
                  </p>
                </Banner>
              )}
              <div className="mt-3 flex gap-2">
                <Button variant="primary" size="sm" loading={busy} onClick={() => setConfirmApply(true)}>
                  确认应用
                </Button>
                <Button size="sm" onClick={() => setPreview(null)}>
                  放弃
                </Button>
              </div>
            </div>
          )}
        </Card>
        <Card>
          <CardHeader
            title="配置版本历史"
            extra={
              <Button
                size="sm"
                icon={<RotateCcw size={14} />}
                loading={busy}
                onClick={() => setConfirmRollback(true)}
              >
                回滚到上一版本
              </Button>
            }
          />
          <DataTable
            rows={revisions}
            rowKey={(r) => r.id}
            state={loading ? "loading" : "ready"}
            onRetry={() => void load()}
            pageSize={8}
            columns={[
              {
                key: "version",
                title: "版本",
                sortValue: (r) => r.version,
                render: (r) => "v" + r.version,
              },
              {
                key: "state",
                title: "状态",
                render: (r) => (
                  <Tag tone={r.state === "applied" ? "ok" : r.state === "draft" ? "brand" : "neutral"}>
                    {r.state === "applied" ? "已应用" : r.state === "draft" ? "草稿" : r.state}
                  </Tag>
                ),
              },
              {
                key: "at",
                title: "创建时间",
                sortValue: (r) => r.created_at,
                render: (r) => fmtDateTime(r.created_at),
              },
              {
                key: "applied",
                title: "应用时间",
                render: (r) => (r.applied_at ? fmtDateTime(r.applied_at) : "—"),
              },
              {
                key: "actions",
                title: "操作",
                render: (r) =>
                  r.state === "draft" ? (
                    <Button size="sm" onClick={() => setApplyId(r.id)}>
                      应用此版本
                    </Button>
                  ) : (
                    "—"
                  ),
              },
            ]}
          />
        </Card>
      </div>
      <ConfirmDialog
        open={confirmApply}
        spec={{
          title: "应用服务配置",
          target: "OpenVPN 服务参数（新版本）",
          impact: [
            "通过代理写入结构化配置并标记版本为已应用。",
            ...changedKeys
              .map((k) => serviceFields.find((f) => f.key === k))
              .filter((f): f is ServiceField => Boolean(f?.critical))
              .map((f) => `⚠️ ${f.label}：${f.impact}`),
            serviceFields.some((f) => f.restart && changedKeys.includes(f.key))
              ? "包含需重启参数：应用后需要受控重启才能生效。"
              : "无需重启即可生效。",
          ],
          interruption: "应用期间服务可能短暂中断。",
          confirmLabel: "创建应用任务",
          danger: changedKeys.some((k) => serviceFields.find((f) => f.key === k)?.critical),
        }}
        onCancel={() => setConfirmApply(false)}
        onConfirm={() => preview && void doApply(preview.revision_id)}
        busy={busy}
      />
      <ConfirmDialog
        open={confirmRestore}
        spec={{
          title: "恢复默认值",
          target: "服务参数表单",
          impact: [
            "清空当前未应用的编辑草稿，表单恢复为当前生效（推荐默认）配置。",
            "不会修改服务端任何文件，也不会创建配置版本。",
          ],
          interruption: "无服务中断。",
          confirmLabel: "恢复默认值",
        }}
        onCancel={() => setConfirmRestore(false)}
        onConfirm={() => void doRestoreDefaults()}
      />
      <ConfirmDialog
        open={confirmRollback}
        spec={{
          title: "回滚服务配置",
          target: "最近一次已应用版本",
          impact: ["重新应用上一个版本的参数。", "回滚同样记录审计。"],
          interruption: "回滚期间服务可能短暂中断。",
          confirmLabel: "创建回滚任务",
        }}
        onCancel={() => setConfirmRollback(false)}
        onConfirm={() => void doRollback()}
        busy={busy}
      />
      {applyId && !confirmApply && (
        <Modal
          open
          title="应用配置版本"
          onClose={() => setApplyId("")}
          footer={
            <>
              <Button onClick={() => setApplyId("")}>取消</Button>
              <Button variant="primary" loading={busy} onClick={() => void doApply(applyId)}>
                确认应用
              </Button>
            </>
          }
        >
          <Banner tone="warn">
            将应用所选配置版本（{applyId.slice(0, 8)}…）。请确认参数无误后继续。
          </Banner>
        </Modal>
      )}
    </div>
  );
}
