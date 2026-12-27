import { useEffect, useMemo, useRef, useState } from "react";
import { FileText, History, Plus, Radar, RotateCcw, Server, Trash2, Undo2 } from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
  DescList,
  Field,
  FormActionBar,
  Input,
  PageHeader,
  Checkbox,
  Select,
} from "../../ds/primitives";
import { Banner } from "../../ds/feedback";
import { Modal, ConfirmDialog, useToast } from "../../ds/overlay";
import { OnlineBadge, Tag } from "../../ds/status";
import { DataTable } from "../../ds/table";
import { useOps, useRefreshOnOpsComplete, TERMINAL } from "../../state/ops";
import { useConfig } from "../ConfigStore";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import {
  listServerConfigRevisions,
  getServerConfigDefaults,
  previewServerConfig,
  applyServerConfig,
  rollbackServerConfig,
  getServiceStatus,
  getServerConfigDetail,
  listServerRoutes,
  createServerRoute,
  importServerRoutes,
  deleteServerRoute,
  deleteServerConfigRevision,
  discoverNetwork,
  runNetworkDiscover,
  type ApiServerConfigRevision,
  watchOperation,
  type ApiOperation,
} from "../../api/admin";
import type { ApiServerStatus, ApiServerRoute, ApiHostProbeResult } from "../../api/types";

type ServiceField = {
  key: string;
  label: string;
  kind: "select" | "number" | "text" | "bool";
  options?: string[];
  hint?: string;
  restart?: boolean;
  readOnly?: boolean;
  impact?: string;
  critical?: boolean;
  // 该字段变更后已签发的 .ovpn 是否失效（需重新签发/下载）。
  // 仅协议、加密套件等写入客户端配置的字段为 true；虚拟网段等
  // 服务端下发型字段客户端重连即生效，不应显示"重新签发"提示。
  requiresReissue?: boolean;
  // 服务端未配置该参数时表单展示的默认值；预检/应用时会一并写入配置。
  defaultValue?: string;
};

const serviceFields: ServiceField[] = [
  {
    key: "protocol",
    label: "监听协议",
    kind: "select",
    options: ["udp", "tcp"],
    restart: true,
    impact: "修改后已签发客户端的 .ovpn 配置将失效，需重新下载",
    critical: true,
    requiresReissue: true,
  },
  {
    key: "port",
    label: "监听端口",
    kind: "number",
    hint: "容器内部端口固定为 1194；宿主机映射由部署配置管理",
    readOnly: true,
  },
  {
    key: "cipher",
    label: "加密套件",
    kind: "select",
    options: ["AES-256-GCM", "AES-128-GCM"],
    restart: true,
    impact: "修改后客户端与服务端加密套件不匹配，握手将失败",
    critical: true,
    requiresReissue: true,
  },
  {
    key: "topology",
    label: "拓扑",
    kind: "select",
    options: ["subnet"],
    readOnly: true,
    impact: "系统固定为 subnet，确保固定 IP、CCD 和客户端配置保持一致",
  },
  {
    key: "server",
    label: "虚拟地址网段",
    kind: "text",
    hint: "格式：网段/掩码，如 10.9.0.0/255.255.255.0 或 10.9.0.0/24；掩码长度 /16-/30",
    restart: true,
    impact:
      "修改后地址池同步迁移，网段外的固定 IP 将被回收，宿主机 NAT 按新网段重建；客户端重连即生效，.ovpn 无需重新下载",
    critical: true,
  },
  {
    key: "keepalive",
    label: "Keepalive（如 10 60）",
    kind: "text",
    hint: "间隔与超时（秒）",
    restart: true,
    impact: "仅影响服务端心跳检测，不影响客户端连接",
  },
  {
    key: "persist_key",
    label: "持久化本地端口",
    kind: "bool",
    restart: true,
    impact: "仅影响服务端进程行为，不影响客户端",
  },
  {
    key: "max_clients",
    label: "客户端上限",
    kind: "number",
    hint: "≥1",
    restart: true,
    impact: "限制并发连接数，不影响已有客户端",
    defaultValue: "253",
  },
  {
    key: "log",
    label: "日志级别",
    kind: "select",
    options: ["level0", "level3", "level5"],
    restart: true,
    impact: "应用配置时会自动受控重启 OpenVPN",
  },
  {
    key: "status",
    label: "状态版本",
    kind: "select",
    options: ["1", "3"],
    restart: true,
    impact: "应用配置时会自动受控重启 OpenVPN",
  },
  {
    key: "client_to_client",
    label: "客户端互访",
    kind: "bool",
    hint: "client-to-client",
    restart: true,
    defaultValue: "true",
    impact: "开启后客户端之间可直接通过隧道 IP 互访；应用时受控重启生效，客户端 .ovpn 无需重新下载",
  },
  {
    key: "duplicate_cn",
    label: "重复 CN",
    kind: "bool",
    readOnly: true,
    impact: "系统固定关闭，避免同名证书造成身份混淆",
  },
];

// describeTaskResult renders a human-readable summary of an apply/rollback
// operation result, including the virtual-subnet migration report when present.
function describeTaskResult(label: string, op: ApiOperation): string {
  const result = (op.result ?? {}) as {
    version?: number;
    subnet?: {
      old_cidr?: string;
      new_cidr?: string;
      released_allocations?: number;
      nat_reapplied?: boolean;
      warnings?: string[];
    };
  };
  const parts: string[] = [];
  parts.push(
    result.version
      ? `配置版本 v${result.version} 已应用，OpenVPN 已完成受控重启。`
      : `${label}任务已完成。`,
  );
  const subnet = result.subnet;
  if (subnet?.old_cidr && subnet.new_cidr) {
    parts.push(
      `虚拟地址网段已从 ${subnet.old_cidr} 迁移到 ${subnet.new_cidr}，回收网段外固定 IP ${subnet.released_allocations ?? 0} 个，宿主机 NAT${subnet.nat_reapplied ? "已按新网段重建" : "未重建，请到网络管理页手动应用"}。`,
    );
  }
  if (subnet?.warnings?.length) {
    parts.push(`注意：${subnet.warnings.join("；")}`);
  }
  return parts.join("");
}

export default function ServiceConfig() {
  const { refresh } = useOps();
  const { refreshServerRoutes } = useConfig();
  const toast = useToast();
  const [revisions, setRevisions] = useState<ApiServerConfigRevision[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [values, setValues] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [preview, setPreview] = useState<{
    revision_id: string;
    values: Record<string, unknown>;
  } | null>(null);
  const previewRef = useRef<HTMLDivElement | null>(null);
  const [applyId, setApplyId] = useState("");
  const [confirmApply, setConfirmApply] = useState(false);
  const [confirmRollback, setConfirmRollback] = useState(false);
  const [confirmRestore, setConfirmRestore] = useState(false);
  const [restoredDefaults, setRestoredDefaults] = useState<Record<string, string> | null>(null);
  // 应用/回滚任务的结果跟踪：任务是异步执行的，页面必须轮询任务状态并把
  // 成功/失败（含网段迁移摘要与警告）显式呈现，而不是静默刷新。
  const [taskLabel, setTaskLabel] = useState("");
  const [taskOutcome, setTaskOutcome] = useState<ApiOperation | null>(null);
  const taskWatchStop = useRef<(() => void) | null>(null);

  useEffect(() => () => taskWatchStop.current?.(), []);

  const watchTaskOutcome = (label: string, operationId: string) => {
    taskWatchStop.current?.();
    setTaskLabel(label);
    setTaskOutcome(null);
    taskWatchStop.current = watchOperation(operationId, (remote) => {
      setTaskOutcome(remote);
      if (!TERMINAL.includes(remote.state)) return;
      taskWatchStop.current = null;
      void refresh();
      void load();
      if (remote.state === "succeeded") {
        toast({ tone: "ok", title: `${label}成功`, desc: describeTaskResult(label, remote) });
      } else {
        toast({
          tone: "bad",
          title: `${label}未成功`,
          desc: remote.error_message || `任务状态：${remote.state}，请到任务中心查看。`,
        });
      }
    });
  };

  // Service information card.
  const [status, setStatus] = useState<ApiServerStatus | null>(null);
  const [statusError, setStatusError] = useState("");
  const [statusBusy, setStatusBusy] = useState(false);
  // Route table card.
  const [routes, setRoutes] = useState<ApiServerRoute[]>([]);
  const [routesLoading, setRoutesLoading] = useState(true);
  const [routesError, setRoutesError] = useState("");
  const [routeModal, setRouteModal] = useState(false);
  const [routeCidr, setRouteCidr] = useState("");
  const [routeBusy, setRouteBusy] = useState(false);
  const [routeDelete, setRouteDelete] = useState<ApiServerRoute | null>(null);
  // 配置版本历史：草稿版本删除。
  const [revisionDelete, setRevisionDelete] = useState<ApiServerConfigRevision | null>(null);
  const [revisionBusy, setRevisionBusy] = useState(false);
  // Discovery card (migrated from the network management page).
  const [probe, setProbe] = useState<ApiHostProbeResult | null>(null);
  const [probeBusy, setProbeBusy] = useState(false);
  const [probeError, setProbeError] = useState("");
  const [discoverOpen, setDiscoverOpen] = useState(false);
  const [selectedImport, setSelectedImport] = useState<Set<string>>(new Set());
  // Dialogs.
  const [historyOpen, setHistoryOpen] = useState(false);
  const [detailOpen, setDetailOpen] = useState(false);
  const [detailLines, setDetailLines] = useState<string[]>([]);
  const [detailBusy, setDetailBusy] = useState(false);

  // Discovery duplicate/overlap analysis: exact duplicates are pre-unchecked
  // (import is idempotent); overlapping/contained segments are warned but allowed.
  const discoveryMap = useMemo(() => {
    const map = new Map<string, { exists: boolean; overlap: boolean }>();
    for (const cidr of probe?.routes ?? []) {
      const parsed = parseCidr(cidr);
      let exists = false;
      let overlap = false;
      if (parsed) {
        for (const route of routes) {
          const routeBits = bitsOfMask(route.mask);
          if (route.network === parsed.network && routeBits === parsed.bits) {
            exists = true;
            break;
          }
          if (overlapsCidr(parsed, { network: route.network, bits: routeBits })) overlap = true;
        }
      }
      map.set(cidr, { exists, overlap });
    }
    return map;
  }, [probe, routes]);
  const analyzeDiscovered = (cidr: string) =>
    discoveryMap.get(cidr) ?? { exists: false, overlap: false };
  const overlapWarn = (probe?.routes ?? []).some((cidr) => {
    const a = analyzeDiscovered(cidr);
    return a.overlap && !a.exists;
  });

  // The dialog seeds its selection only once probe data is available for the
  // open dialog: everything except exact duplicates. Depending on discoverOpen
  // alone races with the async probe load — a click before the first discovery
  // response arrives would seed an empty selection. Depending on probe/routes
  // alone would re-seed (and clobber user edits) whenever a background refresh
  // swaps the probe object identity, so guard with a ref: seed at most once per
  // dialog open, after the first probe with data lands.
  const seededRef = useRef(false);
  const analyze = analyzeDiscovered;
  useEffect(() => {
    if (!discoverOpen || seededRef.current || !probe) return;
    seededRef.current = true;
    const next = new Set((probe.routes ?? []).filter((cidr) => !analyze(cidr).exists));
    setSelectedImport(next);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [discoverOpen, probe]);
  useEffect(() => {
    if (discoverOpen) return;
    seededRef.current = false;
  }, [discoverOpen]);

  // 预检结果出现在较长的表单下方：生成草稿后自动滚动到提示区，
  // 避免用户停在页面顶部漏看"预检通过"与关键参数警示。
  useEffect(() => {
    if (!preview) return;
    previewRef.current?.scrollIntoView?.({ behavior: "smooth", block: "start" });
  }, [preview]);

  const latest = revisions.find((r) => r.state === "applied") ?? revisions[0];

  const load = async () => {
    setLoading(true);
    setError("");
    try {
      const result = await listServerConfigRevisions();
      setRevisions(result.items);
    } catch (cause) {
      setError(requestFailureMessage(cause, "配置版本读取失败"));
    } finally {
      setLoading(false);
    }
  };

  const loadStatus = async () => {
    setStatusBusy(true);
    setStatusError("");
    try {
      setStatus(await getServiceStatus());
    } catch (cause) {
      setStatusError(requestFailureMessage(cause, "服务状态读取失败"));
    } finally {
      setStatusBusy(false);
    }
  };

  const loadRoutes = async () => {
    setRoutesLoading(true);
    setRoutesError("");
    try {
      const result = await listServerRoutes();
      setRoutes(result.routes ?? []);
      // 同步共享的 ConfigStore，网络管理等页面切回时无需刷新页面即可看到最新路由。
      void refreshServerRoutes();
    } catch (cause) {
      setRoutesError(requestFailureMessage(cause, "路由表读取失败"));
    } finally {
      setRoutesLoading(false);
    }
  };

  const loadProbe = async () => {
    try {
      const result = await discoverNetwork();
      setProbe(result?.probe ?? null);
    } catch (cause) {
      setProbe(null);
      setProbeError(requestFailureMessage(cause, "历史网络探测结果读取失败"));
    }
  };

  useRefreshOnOpsComplete(() => {
    void load();
    void loadRoutes();
    void loadStatus();
  });
  useEffect(() => {
    void load();
    void loadRoutes();
    void loadStatus();
    void loadProbe();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const currentValues: Record<string, string> = {};
  const raw = (latest?.values ?? {}) as Record<string, unknown>;
  for (const f of serviceFields) {
    if (f.key === "topology") {
      currentValues[f.key] = "subnet";
      continue;
    }
    const v = raw[f.key];
    if (typeof v === "boolean") currentValues[f.key] = v ? "true" : "false";
    else if (v !== undefined && v !== null) currentValues[f.key] = String(v);
  }
  // 历史版本没有 server 字段：用服务状态里的实时虚拟地址兜底展示，
  // 保证表单值与运行中的 OpenVPN 一致（格式同为 网段/掩码）。
  if (currentValues.server === undefined && status?.virtual_address) {
    currentValues.server = status.virtual_address;
  }

  const edit = (key: string, value: string) => {
    if (serviceFields.find((field) => field.key === key)?.readOnly) return;
    setValues((prev) => ({ ...prev, [key]: value }));
    // A preview is a concrete draft revision. Any edit after preview must
    // invalidate it so the apply button can never publish stale values.
    setPreview(null);
  };

  // 表单展示值：编辑草稿 > 当前生效版本 > 字段默认值。
  const resolveValue = (f: ServiceField): string => {
    const edited = values[f.key];
    if (edited !== undefined) return edited;
    const current = currentValues[f.key];
    if (current !== undefined && current !== "") return current;
    return f.defaultValue ?? "";
  };

  // 预检/应用提交时的字段默认值兜底：服务端从未配置过该参数时，
  // 用字段默认值补齐，保证表单展示与实际下发一致。
  const fieldDefaults = (): Record<string, string> => {
    const out: Record<string, string> = {};
    for (const f of serviceFields) {
      if (f.defaultValue === undefined) continue;
      const current = currentValues[f.key];
      if (current === undefined || current === "") out[f.key] = f.defaultValue;
    }
    return out;
  };

  const toTyped = (map: Record<string, string>): Record<string, unknown> => {
    const out: Record<string, unknown> = {};
    for (const [k, v] of Object.entries(map)) {
      const field = serviceFields.find((f) => f.key === k);
      if (!field) continue;
      if (field.kind === "number") out[k] = Number(v);
      else if (field.kind === "bool") out[k] = v === "true";
      else out[k] = v;
    }
    out.topology = "subnet";
    // 虚拟网段留空表示"不修改"：不提交该字段，服务端保留现有 server 指令。
    if (typeof out.server === "string" && out.server.trim() === "") delete out.server;
    return out;
  };

  const doPreview = async (
    draft: Record<string, string> = values,
    defaults: Record<string, string> | null = restoredDefaults,
  ) => {
    setBusy(true);
    setError("");
    setPreview(null);
    try {
      const typed = toTyped({
        ...fieldDefaults(),
        ...currentValues,
        ...(defaults ?? {}),
        ...draft,
      });
      const result = await previewServerConfig(typed);
      setPreview({ revision_id: result.revision_id, values: typed });
    } catch (cause) {
      setError(requestFailureMessage(cause, "配置预检失败"));
    } finally {
      setBusy(false);
    }
  };

  const doApply = async (id: string) => {
    setBusy(true);
    setError("");
    try {
      const result = await applyServerConfig(id);
      watchTaskOutcome("应用", result.operation_id);
      await refresh();
      setConfirmApply(false);
      setApplyId("");
      setPreview(null);
      setValues({});
      setRestoredDefaults(null);
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "应用任务创建失败"));
    } finally {
      setBusy(false);
    }
  };

  const doRollback = async () => {
    setBusy(true);
    setError("");
    try {
      const result = await rollbackServerConfig();
      watchTaskOutcome("回滚", result.operation_id);
      await refresh();
      setConfirmRollback(false);
      setRestoredDefaults(null);
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "回滚任务创建失败"));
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
      await doPreview(next, next);
    } catch (cause) {
      setError(requestFailureMessage(cause, "推荐默认值读取失败"));
    } finally {
      setBusy(false);
    }
  };

  const doCreateRoute = async () => {
    setRouteBusy(true);
    try {
      await createServerRoute(routeCidr.trim());
      setRouteModal(false);
      setRouteCidr("");
      await loadRoutes();
      toast({ tone: "ok", title: "路由已添加", desc: "新签发证书将默认推送该网段。" });
    } catch (cause) {
      setError(requestFailureMessage(cause, "路由新增失败"));
    } finally {
      setRouteBusy(false);
    }
  };

  const doDeleteRoute = async () => {
    if (!routeDelete) return;
    setRouteBusy(true);
    try {
      await deleteServerRoute(routeDelete.id);
      setRouteDelete(null);
      await loadRoutes();
      toast({
        tone: "ok",
        title: "路由已删除",
        desc: "已签发证书不受影响，后续签发不再推送该网段。",
      });
    } catch (cause) {
      setError(requestFailureMessage(cause, "路由删除失败"));
    } finally {
      setRouteBusy(false);
    }
  };

  const doDeleteRevision = async () => {
    if (!revisionDelete) return;
    setRevisionBusy(true);
    try {
      await deleteServerConfigRevision(revisionDelete.id);
      // 被删草稿若正是当前预检生成的版本，预检条随之失效。
      if (preview?.revision_id === revisionDelete.id) setPreview(null);
      setRevisionDelete(null);
      await load();
      toast({ tone: "ok", title: "草稿版本已删除", desc: "该草稿已从版本历史中移除。" });
    } catch (cause) {
      setError(requestFailureMessage(cause, "草稿版本删除失败"));
    } finally {
      setRevisionBusy(false);
    }
  };

  const doImportRoutes = async (cidrs: string[]) => {
    setBusy(true);
    try {
      const result = await importServerRoutes(cidrs);
      setDiscoverOpen(false);
      await loadRoutes();
      toast({
        tone: "ok",
        title: "发现路由已导入",
        desc: `新增 ${result.count} 条路由到路由表，新签发证书将默认推送。`,
      });
    } catch (cause) {
      setError(requestFailureMessage(cause, "路由导入失败"));
    } finally {
      setBusy(false);
    }
  };

  const doRunProbe = async () => {
    setProbeBusy(true);
    setProbeError("");
    try {
      const result = await runNetworkDiscover();
      setProbe(result?.probe ?? null);
    } catch (cause) {
      setProbeError(requestFailureMessage(cause, "宿主网络探测执行失败"));
    } finally {
      setProbeBusy(false);
    }
  };

  const openDetail = async () => {
    setDetailOpen(true);
    setDetailBusy(true);
    try {
      const result = await getServerConfigDetail();
      setDetailLines(result.lines ?? []);
    } catch (cause) {
      setDetailLines([]);
      setError(requestFailureMessage(cause, "服务器配置读取失败"));
    } finally {
      setDetailBusy(false);
    }
  };

  const effectiveValues = { ...currentValues, ...(restoredDefaults ?? {}), ...values };
  const changedKeys = serviceFields
    .map((f) => f.key)
    .filter((key) => !serviceFields.find((f) => f.key === key)?.readOnly)
    // 两侧都按“未设置 = 空串”比较：否则当前版本缺失的字段（如从未配置过
    // max_clients）会被 undefined !== "" 误判为已修改。
    .filter((k) => (effectiveValues[k] ?? "") !== (currentValues[k] ?? ""));
  // 修改摘要展示字段标签而非内部 key（如"虚拟地址网段"而非"server"）。
  const changedLabels = changedKeys.map((k) => serviceFields.find((f) => f.key === k)?.label ?? k);

  const routeTableState = routesError ? "error" : routesLoading ? "loading" : "ready";

  return (
    <div className="space-y-4">
      <PageHeader
        title="服务配置"
        desc="OpenVPN 服务参数的版本化配置与变更流程"
        actions={
          <>
            <Button size="sm" icon={<History size={14} />} onClick={() => setHistoryOpen(true)}>
              配置版本历史
            </Button>
            <Button size="sm" icon={<FileText size={14} />} onClick={() => void openDetail()}>
              服务器配置详情
            </Button>
          </>
        }
      />
      {error && <Banner tone="bad">{error}</Banner>}
      {taskOutcome && !TERMINAL.includes(taskOutcome.state) && (
        <Banner tone="info">
          {taskLabel}任务执行中：发布配置并受控重启 OpenVPN，完成后本页会自动刷新并显示结果。
        </Banner>
      )}
      {taskOutcome?.state === "succeeded" && (
        <Banner tone="ok" title={`${taskLabel}成功`}>
          {describeTaskResult(taskLabel, taskOutcome)}
        </Banner>
      )}
      {taskOutcome && TERMINAL.includes(taskOutcome.state) && taskOutcome.state !== "succeeded" && (
        <Banner tone="bad" title={`${taskLabel}未成功（${taskOutcome.state}）`}>
          {taskOutcome.error_message || "任务未成功完成，请到任务中心查看详情。"}
        </Banner>
      )}
      <Card>
        <CardHeader
          title="服务信息"
          desc="OpenVPN 服务实时状态"
          extra={
            <Button
              size="sm"
              icon={<RotateCcw size={14} />}
              loading={statusBusy}
              onClick={() => void loadStatus()}
            >
              刷新
            </Button>
          }
        />
        <div className="px-4 py-4">
          {statusError && (
            <Banner tone="bad" className="mb-3">
              {statusError}
            </Banner>
          )}
          {status ? (
            <DescList
              items={[
                {
                  label: "服务状态",
                  value: status.online ? <OnlineBadge /> : <Tag tone="bad">离线</Tag>,
                },
                { label: "服务 PID", value: status.pid != null ? String(status.pid) : "—" },
                { label: "设备名称", value: status.device ?? "—" },
                {
                  label: "端口/协议",
                  value:
                    currentValues.port || currentValues.protocol
                      ? `${currentValues.port || "?"}/${currentValues.protocol || "?"}`
                      : "—",
                },
                { label: "运行时间", value: status.uptime || "—" },
                { label: "虚拟地址", value: status.virtual_address ?? "—" },
                { label: "OpenVPN 版本", value: status.version || "—" },
                { label: "在线会话", value: String(status.sessions) },
              ]}
            />
          ) : (
            <div className="text-sm text-ink-2">服务状态暂不可用。</div>
          )}
        </div>
      </Card>
      <Card>
        <CardHeader
          title="路由信息"
          desc="服务端默认推送路由的唯一权威来源；新签发证书按此表继承默认路由，已签发证书不受影响。"
          extra={
            <>
              <Button size="sm" icon={<Radar size={14} />} onClick={() => setDiscoverOpen(true)}>
                自动发现
              </Button>
              <Button size="sm" icon={<Plus size={14} />} onClick={() => setRouteModal(true)}>
                新增路由
              </Button>
            </>
          }
        />
        <DataTable
          rows={routes}
          rowKey={(r) => r.id}
          state={routeTableState}
          onRetry={() => void loadRoutes()}
          empty="路由表为空，可手动新增或点击右上角自动发现导入。"
          pageSize={8}
          columns={[
            {
              key: "network",
              title: "网络",
              sortValue: (r) => r.network,
              render: (r) => r.network,
            },
            { key: "mask", title: "掩码", render: (r) => r.mask },
            {
              key: "cidr",
              title: "CIDR",
              sortValue: (r) => r.network,
              render: (r) => (
                <span className="font-mono text-[12.5px]">
                  {r.network}/{r.mask === "255.255.255.255" ? 32 : bitsOfMask(r.mask)}
                </span>
              ),
            },
            {
              key: "created",
              title: "创建时间",
              sortValue: (r) => r.created_at,
              render: (r) => fmtDateTime(r.created_at),
            },
            {
              key: "updated",
              title: "更新时间",
              sortValue: (r) => r.updated_at,
              render: (r) => fmtDateTime(r.updated_at),
            },
            {
              key: "actions",
              title: "操作",
              render: (r) => (
                <Button
                  size="sm"
                  variant="danger"
                  icon={<Trash2 size={13} />}
                  onClick={() => setRouteDelete(r)}
                >
                  删除
                </Button>
              ),
            },
          ]}
        />
      </Card>
      <Card>
        <CardHeader
          title="服务参数"
          desc="结构化编辑，不提供原始指令或路径输入；修改需预检后应用"
        />
        <div className="grid gap-x-4 gap-y-3 px-4 py-4 sm:grid-cols-2">
          {serviceFields.map((f) => (
            <Field key={f.key} label={f.label}>
              {f.kind === "select" || f.kind === "bool" ? (
                <Select
                  value={resolveValue(f)}
                  disabled={f.readOnly}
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
                  value={resolveValue(f)}
                  disabled={f.readOnly}
                  onChange={(e) => edit(f.key, e.target.value)}
                />
              )}
              {(f.impact || f.hint) && (
                <p
                  className={`mt-1 truncate text-xs ${f.critical ? "text-bad" : "text-ink-3"}`}
                  title={[f.impact, f.hint].filter(Boolean).join("；")}
                >
                  {f.critical && "⚠️ "}
                  {[f.impact, f.hint].filter(Boolean).join("；")}
                </p>
              )}
            </Field>
          ))}
        </div>
        {changedKeys.length > 0 && (
          <div className="border-t border-line px-4 py-3 text-sm text-ink-2">
            已修改 {changedKeys.length} 项：{changedLabels.join("、")}
          </div>
        )}
        {preview && (
          <div ref={previewRef} className="scroll-mt-20 border-t border-line px-4 py-3">
            <Banner tone="ok" title="预检通过，已生成配置版本">
              新版本已登记（草稿）。确认后会发布配置并自动受控重启 OpenVPN。
            </Banner>
            {changedKeys.some((k) => serviceFields.find((f) => f.key === k)?.critical) && (
              // Banner 组件自带警示图标，标题里不再重复加 emoji。
              // mt-2：与上方"预检通过"横幅留出间距，避免两块提示贴在一起。
              <Banner tone="warn" title="包含影响客户端连接的关键参数" className="mt-2">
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
                {changedKeys.some((k) => {
                  const field = serviceFields.find((f) => f.key === k);
                  return Boolean(field?.critical && field?.requiresReissue);
                }) && (
                  <p className="mt-2 text-sm">应用后需要重新签发或下载客户端配置才能恢复连接。</p>
                )}
              </Banner>
            )}
            <div className="mt-3 flex gap-2">
              <Button
                variant="primary"
                size="sm"
                loading={busy}
                onClick={() => setConfirmApply(true)}
              >
                确认应用
              </Button>
              <Button size="sm" onClick={() => setPreview(null)}>
                放弃
              </Button>
            </div>
          </div>
        )}
      </Card>
      <FormActionBar
        changed={changedKeys.length > 0}
        saving={busy}
        saveLabel="预检并生成版本"
        saveIcon={<Server size={14} />}
        onSave={() => void doPreview()}
        savedHint="当前为已应用的服务配置。"
        dirtyHint={
          changedKeys.length > 0
            ? `已修改 ${changedKeys.length} 项：${changedLabels.join("、")}。预检通过后确认应用。`
            : "当前为已应用的服务配置。"
        }
        extra={
          <Button
            size="sm"
            icon={<Undo2 size={14} />}
            disabled={changedKeys.length === 0 && restoredDefaults === null}
            onClick={() => setConfirmRestore(true)}
          >
            恢复默认值
          </Button>
        }
      />
      <Modal
        open={historyOpen}
        title="配置版本历史"
        desc="服务参数的版本化记录；应用草稿版本会创建受控任务。"
        width={720}
        onClose={() => setHistoryOpen(false)}
        footer={
          <Button
            size="sm"
            icon={<RotateCcw size={14} />}
            loading={busy}
            onClick={() => {
              setHistoryOpen(false);
              setConfirmRollback(true);
            }}
          >
            回滚到上一版本
          </Button>
        }
      >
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
                <Tag
                  tone={r.state === "applied" ? "ok" : r.state === "draft" ? "brand" : "neutral"}
                >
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
                  <div className="flex items-center gap-2">
                    <Button size="sm" onClick={() => setApplyId(r.id)}>
                      应用此版本
                    </Button>
                    <Button
                      size="sm"
                      variant="danger"
                      icon={<Trash2 size={13} />}
                      aria-label="删除此版本"
                      title="删除此版本"
                      onClick={() => setRevisionDelete(r)}
                    />
                  </div>
                ) : (
                  "—"
                ),
            },
          ]}
        />
      </Modal>
      <Modal
        open={detailOpen}
        title="服务器配置详情"
        desc="server.conf 原文（只读）；修改请通过上方结构化表单预检后应用。"
        width={720}
        onClose={() => setDetailOpen(false)}
      >
        {detailBusy ? (
          <div className="text-sm text-ink-2">读取中…</div>
        ) : (
          <div className="max-h-[60dvh] overflow-auto rounded-md border border-line bg-subtle p-3 font-mono text-[12.5px] leading-6">
            {detailLines.length === 0 ? (
              <div className="text-ink-3">（空文件或读取失败）</div>
            ) : (
              detailLines.map((line, index) => (
                <div key={index} className="flex gap-3">
                  <span className="w-8 shrink-0 select-none text-right text-ink-3">
                    {index + 1}
                  </span>
                  <span className="whitespace-pre-wrap break-all">{line}</span>
                </div>
              ))
            )}
          </div>
        )}
      </Modal>
      <Modal
        open={routeModal}
        title="新增路由"
        desc="输入 IPv4 CIDR（如 172.16.20.0/24），将作为服务端默认推送路由。"
        onClose={() => setRouteModal(false)}
        footer={
          <>
            <Button onClick={() => setRouteModal(false)}>取消</Button>
            <Button
              variant="primary"
              loading={routeBusy}
              disabled={!routeCidr.trim()}
              onClick={() => void doCreateRoute()}
            >
              添加
            </Button>
          </>
        }
      >
        <Field label="路由网段（CIDR）" hint="例如 172.16.20.0/24；网络位将自动归一化">
          <Input
            value={routeCidr}
            onChange={(e) => setRouteCidr(e.target.value)}
            placeholder="172.16.20.0/24"
            className="font-mono"
          />
        </Field>
      </Modal>
      <Modal
        open={discoverOpen}
        title="自动发现宿主机路由 / DNS"
        desc="在宿主机上运行一次性采集容器（自动创建、自动删除），勾选发现的路由网段导入路由表。"
        width={720}
        onClose={() => setDiscoverOpen(false)}
        footer={
          <>
            <Button onClick={() => setDiscoverOpen(false)}>取消</Button>
            <Button
              variant="primary"
              loading={busy}
              disabled={selectedImport.size === 0}
              onClick={() => void doImportRoutes(Array.from(selectedImport))}
            >
              导入选中路由（{selectedImport.size} 条）
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <div className="flex items-center justify-between gap-2">
            <div className="text-xs text-ink-2">
              在宿主机上运行一次性采集容器（自动创建、自动删除）。
            </div>
            <Button
              size="sm"
              variant="primary"
              icon={<Radar size={14} />}
              loading={probeBusy}
              onClick={() => void doRunProbe()}
            >
              检测网络路由
            </Button>
          </div>
          {probeError && <Banner tone="bad">{probeError}</Banner>}
          {!probeError && !probe && (
            <div className="text-sm text-ink-2">
              尚未采集。点击"检测网络路由"在宿主机上发现业务网段与 DNS；采集容器执行后自动删除。
            </div>
          )}
          {probe && probe.exists && (
            <>
              <div className="flex flex-wrap items-center gap-2 text-sm text-ink-2">
                <Tag tone={probe.fresh ? "ok" : "warn"}>
                  {probe.fresh ? "采集结果新鲜" : "采集结果较旧"}
                </Tag>
                {probe.collected_at && <span>采集时间：{fmtDateTime(probe.collected_at)}</span>}
                <span>
                  路由 {probe.routes.length} 条 · DNS {probe.dns.length} 个
                </span>
              </div>
              {overlapWarn && (
                <Banner tone="warn">
                  部分发现网段与现有路由重叠，导入后新签发证书将同时推送两条路由。
                </Banner>
              )}
              <div>
                <div className="mb-1 text-xs font-medium text-ink-2">发现的路由（CIDR）</div>
                <div className="max-h-48 space-y-1 overflow-auto rounded-md border border-line bg-subtle px-2.5 py-2">
                  {probe.routes.length ? (
                    probe.routes.map((cidr) => {
                      const analysis = analyzeDiscovered(cidr);
                      return (
                        <div key={cidr} className="flex items-center gap-2">
                          <Checkbox
                            checked={selectedImport.has(cidr)}
                            onChange={(v) =>
                              setSelectedImport((prev) => {
                                const next = new Set(prev);
                                if (v) next.add(cidr);
                                else next.delete(cidr);
                                return next;
                              })
                            }
                          />
                          <span className="font-mono text-sm">{cidr}</span>
                          {analysis.exists && <Tag tone="neutral">已存在</Tag>}
                          {analysis.overlap && !analysis.exists && <Tag tone="warn">重叠</Tag>}
                        </div>
                      );
                    })
                  ) : (
                    <div className="font-mono text-sm text-ink-3">（无）</div>
                  )}
                </div>
              </div>
              <div>
                <div className="mb-1 text-xs font-medium text-ink-2">发现的 DNS</div>
                <div className="max-h-40 overflow-auto rounded-md border border-line bg-subtle px-2.5 py-2 font-mono text-sm">
                  {probe.dns.length ? probe.dns.join("\n") : "（无）"}
                </div>
              </div>
              <div className="text-xs text-ink-2">
                导入后新签发证书将默认推送这些网段；默认 DNS 可在"网络管理"页一键获取填入。
              </div>
            </>
          )}
          {probe && !probe.exists && (
            <div className="text-sm text-ink-2">暂无采集结果，点击"检测网络路由"开始首次采集。</div>
          )}
        </div>
      </Modal>
      <ConfirmDialog
        open={routeDelete !== null}
        spec={{
          title: "删除服务端路由",
          target: routeDelete ? `${routeDelete.network}/${bitsOfMask(routeDelete.mask)}` : "",
          impact: [
            "从服务端默认推送路由表移除该网段。",
            "已签发证书保持签发时的冻结快照，不受影响；后续新签发证书不再继承该网段。",
            "不修改宿主机 NAT 规则，如需调整请到网络管理页重新应用。",
          ],
          interruption: "无服务中断。",
          confirmLabel: "删除路由",
          danger: true,
        }}
        onCancel={() => setRouteDelete(null)}
        onConfirm={() => void doDeleteRoute()}
        busy={routeBusy}
      />
      <ConfirmDialog
        open={revisionDelete !== null}
        spec={{
          title: "删除草稿版本",
          target: revisionDelete ? `v${revisionDelete.version}` : "",
          impact: [
            "删除后该草稿版本从版本历史中移除，不可恢复。",
            "若该版本正被应用任务使用，需等待任务结束后再删除。",
            "已应用版本用于回滚，不受影响。",
          ],
          interruption: "无服务中断。",
          confirmLabel: "删除",
          danger: true,
        }}
        onCancel={() => setRevisionDelete(null)}
        onConfirm={() => void doDeleteRevision()}
        busy={revisionBusy}
      />
      <ConfirmDialog
        open={confirmApply}
        spec={{
          title: "应用服务配置",
          target: "OpenVPN 服务参数（新版本）",
          impact: [
            "通过代理写入结构化配置，发布后自动受控重启 OpenVPN 并标记版本为已应用。",
            ...changedKeys
              .map((k) => serviceFields.find((f) => f.key === k))
              .filter((f): f is ServiceField => Boolean(f?.critical))
              .map((f) => `⚠️ ${f.label}：${f.impact}`),
            "应用期间 OpenVPN 会短暂中断，服务恢复后新配置才会生效。",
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

// bitsOfMask converts a dotted-decimal mask back to its prefix length for
// display; unknown masks fall back to 32 so the CIDR column never renders
// garbage.
function bitsOfMask(mask: string): number {
  const parts = mask.split(".").map((part) => Number(part));
  if (parts.length !== 4 || parts.some((part) => Number.isNaN(part) || part < 0 || part > 255)) {
    return 32;
  }
  let bits = 0;
  for (const part of parts) {
    let value = part;
    while (value > 0) {
      bits += value & 1;
      value >>= 1;
    }
  }
  return bits;
}

// parseCidr splits a dotted-quad CIDR into a normalized network address and
// prefix length. Host bits are masked off so 172.16.30.5/24 normalizes to
// 172.16.30.0/24. Returns null for malformed input.
function parseCidr(cidr: string): { network: string; bits: number } | null {
  const [net, prefix] = cidr.split("/");
  const bits = Number(prefix);
  if (!Number.isInteger(bits) || bits < 0 || bits > 32) return null;
  const octets = (net ?? "").split(".").map((part) => Number(part));
  if (octets.length !== 4 || octets.some((n) => Number.isNaN(n) || n < 0 || n > 255)) return null;
  const value = ((octets[0] << 24) | (octets[1] << 16) | (octets[2] << 8) | octets[3]) >>> 0;
  const mask = bits === 0 ? 0 : (~0 << (32 - bits)) >>> 0;
  const networkValue = (value & mask) >>> 0;
  return {
    network: `${(networkValue >>> 24) & 255}.${(networkValue >>> 16) & 255}.${(networkValue >>> 8) & 255}.${networkValue & 255}`,
    bits,
  };
}

// overlapsCidr reports whether two CIDRs share any address: one contains the
// other or their networks intersect under the smaller prefix length.
function overlapsCidr(
  a: { network: string; bits: number },
  b: { network: string; bits: number },
): boolean {
  const pa = parseCidr(`${a.network}/${a.bits}`);
  const pb = parseCidr(`${b.network}/${b.bits}`);
  if (!pa || !pb) return false;
  const smaller = Math.min(pa.bits, pb.bits);
  const mask = smaller === 0 ? 0 : (~0 << (32 - smaller)) >>> 0;
  const toValue = (network: string) => {
    const octets = network.split(".").map((part) => Number(part));
    return ((octets[0] << 24) | (octets[1] << 16) | (octets[2] << 8) | octets[3]) >>> 0;
  };
  return (toValue(pa.network) & mask) >>> 0 === (toValue(pb.network) & mask) >>> 0;
}
