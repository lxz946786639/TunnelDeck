import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react"
import { getOperation, listOperations, watchOperation, type ApiOperation } from "../api/admin"
import type { OpStatus } from "../ds/status"

export type StepStatus = "pending" | "running" | "done" | "failed" | "skipped" | "rolled_back"
export type OpStep = {
  name: string
  status: StepStatus
  at?: string
  detail?: string
  rollback?: boolean
}
export type ItemStatus = "pending" | "running" | "succeeded" | "failed" | "skipped"
export type OpItem = { target: string; status: ItemStatus; message?: string }

export type Operation = {
  id: string
  title: string
  category: string
  target: string
  initiator: string
  createdAt: string
  updatedAt: string
  status: OpStatus
  currentStep: number
  attempts: number
  steps: OpStep[]
  items?: OpItem[]
  error_code?: string
  error_message?: string
  result?: unknown
}

export type SubmitSpec = {
  title: string
  category: string
  target: string
  steps: string[]
  items?: string[]
  auditAction?: string
  auditTarget?: string
  auditDiff?: string
}

export const TERMINAL: ApiOperation["state"][] = [
  "succeeded",
  "failed",
  "partially_failed",
  "rolled_back",
  "manual_recovery_required",
  "cancelled",
]

export function changeLock(ops: Operation[]) {
  return ops.find(
    (op) =>
      ["备份", "恢复", "重启"].includes(op.category) &&
      (!TERMINAL.includes(op.status) || op.status === "manual_recovery_required"),
  )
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
]

function opState(state: string): OpStatus {
  return OP_STATUSES.includes(state as OpStatus) ? (state as OpStatus) : "queued"
}

const operationLabels: Record<string, { title: string; category: string }> = {
  certificate_issue: { title: "证书签发", category: "签发" },
  certificate_renew: { title: "证书续期", category: "证书" },
  certificate_rotate: { title: "证书轮换", category: "证书" },
  certificate_revoke: { title: "证书吊销", category: "证书" },
  crl_publish: { title: "发布 CRL", category: "证书" },
  user_disable: { title: "停用账号", category: "账号" },
  user_restore: { title: "恢复账号", category: "账号" },
  server_config_apply: { title: "应用服务配置", category: "服务配置" },
  server_config_rollback: { title: "回滚服务配置", category: "服务配置" },
  network_apply: { title: "应用网络配置", category: "网络" },
  session_disconnect: { title: "断开会话", category: "连接" },
  backup_create: { title: "创建备份", category: "备份" },
  backup_restore: { title: "恢复备份", category: "恢复" },
  server_restart: { title: "受控重启", category: "重启" },
  user_import: { title: "批量导入账号", category: "账号" },
}

function stepStatus(state: string): StepStatus {
  switch (state) {
    case "running":
    case "claimed":
      return "running"
    case "succeeded":
    case "complete":
    case "completed":
      return "done"
    case "failed":
      return "failed"
    case "skipped":
      return "skipped"
    case "rolled_back":
      return "rolled_back"
    default:
      return "pending"
  }
}

function fromApiOperation(op: ApiOperation): Operation {
  const labels = operationLabels[op.type] || { title: op.type, category: op.target_type || "任务" }
  const target = op.target_id
    ? `${op.target_type} · ${op.target_id}`
    : op.target_type
  return {
    id: op.id,
    title: labels.title,
    category: labels.category,
    target,
    initiator: "",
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
  }
}

type Ctx = {
  ops: Operation[]
  loading: boolean
  error: string
  refresh: () => Promise<void>
  submit: (spec: SubmitSpec, initiator: string, remote?: boolean) => Operation
  syncRemote: (id: string, patch: Partial<Operation>) => void
  upsertOperation: (op: Operation) => void
  openOp: (id: string | null) => void
  openedId: string | null
  centerOpen: boolean
  setCenterOpen: (value: boolean) => void
}

const OpsCtx = createContext<Ctx>(null as unknown as Ctx)

export function OpsProvider({ children }: { children: ReactNode }) {
  const [ops, setOps] = useState<Operation[]>([])
  const [openedId, setOpenedId] = useState<string | null>(null)
  const [centerOpen, setCenterOpen] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState("")
  const stopped = useRef(false)

  useEffect(() => {
    stopped.current = false
    let timer: ReturnType<typeof setTimeout> | undefined
    const load = async () => {
      try {
        const result = await listOperations()
        if (stopped.current) return
        const remote = result.items
        setOps(remote.map(fromApiOperation))
        setError("")
        const pending = remote.filter((op) => !TERMINAL.includes(op.state))
        if (pending.length) {
          timer = setTimeout(load, 1500)
        } else {
          setLoading(false)
        }
      } catch (cause) {
        if (stopped.current) return
        setError(cause instanceof Error ? cause.message : "任务列表读取失败")
        timer = setTimeout(load, 3000)
      }
    }
    void load()
    return () => {
      stopped.current = true
      if (timer) clearTimeout(timer)
    }
  }, [])

  const refresh = async () => {
    const result = await listOperations()
    setOps(result.items.map(fromApiOperation))
    setError("")
  }

  const submit = (_spec: SubmitSpec, _initiator: string, _remote = true): Operation => {
    throw new Error("任务必须由具体功能通过真实 API 创建")
  }

  const syncRemote = (id: string, patch: Partial<Operation>) => {
    setOps((current) => current.map((op) => (op.id === id ? { ...op, ...patch } : op)))
    if (id === openedId) {
      void getOperation(id).then((result) => {
        setOps((current) => current.map((op) => (op.id === id ? fromApiOperation(result.operation) : op)))
      }).catch(() => undefined)
    }
  }

  // upsertOperation inserts or updates a task in the local list so callers can
  // surface a freshly created operation without waiting for the next poll.
  const upsertOperation = (op: Operation) => {
    setOps((current) => {
      const index = current.findIndex((item) => item.id === op.id)
      if (index === -1) return [op, ...current]
      const next = current.slice()
      next[index] = op
      return next
    })
  }

  const startWatch = (id: string) => {
    const stop = watchOperation(id, (remote) => {
      setOps((current) => current.map((op) => (op.id === remote.id ? fromApiOperation(remote) : op)))
    })
    return stop
  }

  useEffect(() => {
    if (!openedId || TERMINAL.includes(ops.find((op) => op.id === openedId)?.status || "")) return
    const stop = startWatch(openedId)
    return stop
  }, [openedId, ops])

  return (
    <OpsCtx.Provider
      value={{ ops, loading, error, refresh, submit, syncRemote, upsertOperation, openOp: setOpenedId, openedId, centerOpen, setCenterOpen }}
    >
      {children}
    </OpsCtx.Provider>
  )
}

export const useOps = () => useContext(OpsCtx)
