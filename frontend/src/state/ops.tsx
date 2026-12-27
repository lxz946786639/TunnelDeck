import { requestFailureMessage } from "../lib/format";
import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { getOperation, listOperations, watchOperation, type ApiOperation } from "../api/admin";
import type { OpStatus } from "../ds/status";
import { isAbortError, LatestRequest } from "../lib/requests";

export type StepStatus = "pending" | "running" | "done" | "failed" | "skipped" | "rolled_back";
export type OpStep = {
  name: string;
  status: StepStatus;
  at?: string;
  detail?: string;
  rollback?: boolean;
};
export type ItemStatus = "pending" | "running" | "succeeded" | "failed" | "skipped";
export type OpItem = { target: string; status: ItemStatus; message?: string };

export type Operation = {
  id: string;
  type?: string;
  title: string;
  category: string;
  target: string;
  targetName?: string;
  summary?: string;
  initiator: string;
  createdAt: string;
  updatedAt: string;
  status: OpStatus;
  currentStep: number;
  attempts: number;
  steps: OpStep[];
  items?: OpItem[];
  error_code?: string;
  error_message?: string;
  result?: unknown;
};

// targetTypeNames maps backend target_type values to Chinese labels so the
// task list and detail never show raw identifiers like "certificate · <uuid>".
const targetTypeNames: Record<string, string> = {
  certificate: "证书",
  user: "账号",
  device: "设备",
  session: "会话",
  backup: "备份",
  system: "系统",
  network: "网络",
};

export type SubmitSpec = {
  title: string;
  category: string;
  target: string;
  steps: string[];
  items?: string[];
  auditAction?: string;
  auditTarget?: string;
  auditDiff?: string;
};

export const TERMINAL: ApiOperation["state"][] = [
  "succeeded",
  "failed",
  "partially_failed",
  "rolled_back",
  "manual_recovery_required",
  "cancelled",
];

export function changeLock(ops: Operation[]) {
  return ops.find(
    (op) =>
      ["备份", "恢复", "重启"].includes(op.category) &&
      (!TERMINAL.includes(op.status) || op.status === "manual_recovery_required"),
  );
}

const OP_STATUSES: OpStatus[] = [
  "queued",
  "running",
  "succeeded",
  "failed",
  "partially_failed",
  "rollback_running",
  "rolled_back",
  "manual_recovery_required",
  "cancelled",
];

function opState(state: string): OpStatus {
  return OP_STATUSES.includes(state as OpStatus) ? (state as OpStatus) : "queued";
}

const operationLabels: Record<string, { title: string; category: string }> = {
  agent_health: { title: "Agent 健康检查", category: "服务" },
  agent_status: { title: "Agent 状态采集", category: "服务" },
  ccd_read: { title: "读取 CCD", category: "网络" },
  ccd_write: { title: "写入 CCD", category: "网络" },
  certificate_policy_apply: { title: "应用路由策略", category: "网络" },
  certificate_issue: { title: "证书签发", category: "签发" },
  certificate_migrate_temp: { title: "临时证书命名迁移", category: "证书" },
  certificate_renew: { title: "证书续期", category: "证书" },
  certificate_rotate: { title: "证书轮换", category: "证书" },
  certificate_revoke: { title: "证书吊销", category: "证书" },
  crl_publish: { title: "发布 CRL", category: "证书" },
  user_disable: { title: "停用账号", category: "账号" },
  user_restore: { title: "恢复账号", category: "账号" },
  user_delete: { title: "删除用户", category: "账号" },
  server_config_apply: { title: "应用服务配置", category: "服务配置" },
  server_config_rollback: { title: "回滚服务配置", category: "服务配置" },
  network_apply: { title: "应用网络配置", category: "网络" },
  network_nat_apply: { title: "应用 NAT 配置", category: "网络" },
  certificate_delete: { title: "删除证书", category: "证书" },
  session_disconnect: { title: "断开会话", category: "连接" },
  backup_create: { title: "创建备份", category: "备份" },
  backup_restore: { title: "恢复备份", category: "恢复" },
  server_restart: { title: "受控重启", category: "重启" },
  user_import: { title: "批量导入账号", category: "账号" },
};

function stepStatus(state: string): StepStatus {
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

// fromApiOperation maps the API payload to the view model, resolving the
// Chinese target label and passing through the server-computed description.
export function fromApiOperation(op: ApiOperation): Operation {
  const labels = operationLabels[op.type] || { title: op.type, category: op.target_type || "任务" };
  const targetType = targetTypeNames[op.target_type] || op.target_type;
  const targetLabel = op.target_name || op.target_id || "";
  const target = targetLabel ? `${targetType} · ${targetLabel}` : targetType;
  return {
    id: op.id,
    type: op.type,
    title: labels.title,
    category: labels.category,
    target,
    targetName: op.target_name,
    summary: op.summary,
    initiator: op.actor || "",
    createdAt: op.created_at,
    updatedAt: op.updated_at,
    status: opState(op.state),
    currentStep: op.current_step,
    attempts: op.attempts,
    error_code: op.error_code,
    error_message: op.error_message,
    result: op.result,
    steps: (op.steps || []).map((step) => ({
      name: step.name,
      status: stepStatus(step.state),
      at: step.finished_at || step.started_at,
      detail: step.detail,
      rollback: /rollback|回滚/i.test(step.name),
    })),
  };
}

function opSignature(op: Operation) {
  return [op.id, op.status, op.updatedAt, op.currentStep, JSON.stringify(op.result ?? null)].join(
    "|",
  );
}

export type OperationRefreshFilter = (op: Operation) => boolean;

type Ctx = {
  ops: Operation[];
  loading: boolean;
  error: string;
  refresh: () => Promise<void>;
  submit: (spec: SubmitSpec, initiator: string, remote?: boolean) => Operation;
  syncRemote: (id: string, patch: Partial<Operation>) => void;
  upsertOperation: (op: Operation) => void;
  openOp: (id: string | null) => void;
  openRemoteOp: (id: string) => Promise<boolean>;
  openedId: string | null;
  centerOpen: boolean;
  setCenterOpen: (value: boolean) => void;
  completedVersion: number;
  lastCompletedOp: Operation | null;
};

const OpsCtx = createContext<Ctx>(null as unknown as Ctx);

export function OpsProvider({ children }: { children: ReactNode }) {
  const [ops, setOps] = useState<Operation[]>([]);
  const [openedId, setOpenedId] = useState<string | null>(null);
  const [centerOpen, setCenterOpen] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [completedVersion, setCompletedVersion] = useState(0);
  const [lastCompletedOp, setLastCompletedOp] = useState<Operation | null>(null);
  const stopped = useRef(false);
  const known = useRef(new Map<string, Operation>());
  const listRequest = useRef(new LatestRequest());
  const detailRequest = useRef(new LatestRequest());

  const applyRemote = (remote: Operation[]) => {
    const previous = known.current;
    const completed = remote.filter(
      (op) =>
        TERMINAL.includes(op.status) &&
        previous.get(op.id) &&
        !TERMINAL.includes(previous.get(op.id)!.status),
    );
    const before = [...previous.values()].map(opSignature).join(";");
    const after = remote.map(opSignature).join(";");
    known.current = new Map(remote.map((op) => [op.id, op]));
    if (after !== before) setOps(remote);
    if (completed.length) {
      setLastCompletedOp(completed[completed.length - 1]);
      setCompletedVersion((value) => value + 1);
    }
  };

  useEffect(() => {
    stopped.current = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let delay = 5000;
    const schedule = () => {
      if (stopped.current) return;
      if (timer) clearTimeout(timer);
      timer = setTimeout(load, delay);
    };
    const load = async () => {
      if (stopped.current) return;
      if (document.visibilityState !== "visible") {
        delay = 5000;
        schedule();
        return;
      }
      const request = listRequest.current.start();
      try {
        const result = await listOperations(request.signal);
        if (stopped.current || !request.isLatest()) return;
        applyRemote(result.items.map(fromApiOperation));
        setError("");
        setLoading(false);
        delay = result.items.some((op) => !TERMINAL.includes(op.state)) ? 1500 : 5000;
        schedule();
      } catch (cause) {
        if (stopped.current || !request.isLatest() || isAbortError(cause)) return;
        setError(requestFailureMessage(cause, "任务列表读取失败"));
        setLoading(false);
        delay = 3000;
        schedule();
      }
    };
    const onVisibility = () => {
      if (document.visibilityState !== "visible" || stopped.current) return;
      if (timer) clearTimeout(timer);
      delay = 0;
      void load();
    };
    document.addEventListener("visibilitychange", onVisibility);
    void load();
    return () => {
      stopped.current = true;
      listRequest.current.cancel();
      detailRequest.current.cancel();
      document.removeEventListener("visibilitychange", onVisibility);
      if (timer) clearTimeout(timer);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const refresh = async () => {
    const request = listRequest.current.start();
    try {
      const result = await listOperations(request.signal);
      if (!request.isLatest()) return;
      applyRemote(result.items.map(fromApiOperation));
      setError("");
    } catch (cause) {
      if (!request.isLatest() || isAbortError(cause)) return;
      setError(requestFailureMessage(cause, "任务列表读取失败"));
    }
  };

  const submit = (_spec: SubmitSpec, _initiator: string, _remote = true): Operation => {
    throw new Error("任务必须由具体功能通过真实 API 创建");
  };

  const syncRemote = (id: string, patch: Partial<Operation>) => {
    setOps((current) => current.map((op) => (op.id === id ? { ...op, ...patch } : op)));
    if (id === openedId) {
      const request = detailRequest.current.start();
      void getOperation(id, request.signal)
        .then((result) => {
          if (!request.isLatest()) return;
          const op = fromApiOperation(result.operation);
          const prior = known.current.get(id);
          known.current.set(id, op);
          setOps((current) => current.map((item) => (item.id === id ? op : item)));
          if (TERMINAL.includes(op.status) && prior && !TERMINAL.includes(prior.status)) {
            setLastCompletedOp(op);
            setCompletedVersion((value) => value + 1);
          }
        })
        .catch((cause) => {
          if (!request.isLatest() || isAbortError(cause)) return;
          setError(requestFailureMessage(cause, "任务详情读取失败"));
        });
    }
  };
  const upsertOperation = (op: Operation) => {
    known.current.set(op.id, op);
    setOps((current) => {
      const index = current.findIndex((item) => item.id === op.id);
      if (index === -1) return [op, ...current];
      const next = current.slice();
      next[index] = op;
      return next;
    });
  };

  const startWatch = (id: string) => {
    const stop = watchOperation(id, (remoteApi) => {
      const remote = fromApiOperation(remoteApi);
      const prior = known.current.get(remote.id);
      known.current.set(remote.id, remote);
      setOps((current) => current.map((op) => (op.id === remote.id ? remote : op)));
      if (TERMINAL.includes(remote.status) && prior && !TERMINAL.includes(prior.status)) {
        setLastCompletedOp(remote);
        setCompletedVersion((value) => value + 1);
      }
    });
    return stop;
  };

  useEffect(() => {
    if (!openedId || TERMINAL.includes(ops.find((op) => op.id === openedId)?.status || "")) return;
    const stop = startWatch(openedId);
    return stop;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [openedId, ops]);

  const openRemoteOp = async (id: string) => {
    try {
      const result = await getOperation(id);
      const op = fromApiOperation(result.operation);
      known.current.set(op.id, op);
      setOps((current) =>
        current.some((item) => item.id === op.id)
          ? current.map((item) => (item.id === op.id ? op : item))
          : [op, ...current],
      );
      setOpenedId(id);
      return true;
    } catch {
      return false;
    }
  };

  const value = useMemo(
    () => ({
      ops,
      loading,
      error,
      refresh,
      submit,
      syncRemote,
      upsertOperation,
      openOp: setOpenedId,
      openRemoteOp,
      openedId,
      centerOpen,
      setCenterOpen,
      completedVersion,
      lastCompletedOp,
    }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [ops, loading, error, openedId, centerOpen, completedVersion, lastCompletedOp],
  );

  return <OpsCtx.Provider value={value}>{children}</OpsCtx.Provider>;
}

// 门户等场景只复用本模块的纯工具（如 useRefreshOnOpsComplete），
// 没有任务中心 Provider 时返回 null，避免解引用崩溃。
export const useOps = () => useContext(OpsCtx);

export function useRefreshOnOpsComplete(
  refresh: () => void | Promise<void>,
  filter?: OperationRefreshFilter,
) {
  const { completedVersion, lastCompletedOp } = useOps();
  const refreshRef = useRef(refresh);
  const filterRef = useRef(filter);
  refreshRef.current = refresh;
  filterRef.current = filter;

  useEffect(() => {
    if (!completedVersion || !lastCompletedOp) return;
    if (filterRef.current && !filterRef.current(lastCompletedOp)) return;
    void refreshRef.current();
  }, [completedVersion, lastCompletedOp]);
}
