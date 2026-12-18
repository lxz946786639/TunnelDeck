import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { uuid } from "../lib/uuid";
import { fmtDate } from "../lib/format";
import type { OpStatus } from "../ds/status";
import { ago } from "../data/mock";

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
  retries?: number;
  parent?: string;
  id: string;
  title: string;
  category: string;
  target: string;
  initiator: string;
  createdAt: string;
  updatedAt: string;
  status: OpStatus;
  steps: OpStep[];
  items?: OpItem[];
  /** 原型模拟参数 */
  checkStep?: (index: number) => string | undefined;
  sim?: {
    rollbackTarget?: string;
    failDetail?: string;
    outcome: "success" | "fail_rollback" | "manual" | "partial";
    failAt?: number;
    itemsStep?: number;
    itemFail?: number[];
  };
};

export function changeLock(ops: Operation[]) {
  return ops.find(
    (o) =>
      ["备份", "恢复", "重启"].includes(o.category) &&
      (!TERMINAL.includes(o.status) || o.status === "manual_recovery_required"),
  );
}
export const TERMINAL: OpStatus[] = [
  "succeeded",
  "failed",
  "partially_failed",
  "rolled_back",
  "manual_recovery_required",
];

const now = () => new Date().toISOString();

const nextId = () => {
  return `op-${fmtDate(now()).replaceAll("-", "")}-${uuid().slice(0, 8)}`;
};

const done = (name: string, min: number, detail?: string): OpStep => ({
  name,
  status: "done",
  at: ago(min),
  detail,
});

const seedOps: Operation[] = [
  {
    id: "op-demo-0031",
    title: "独立设备签发 · 展厅演示终端",
    category: "策略签发",
    target: "独立设备 · 展厅演示终端 · td-dev-a83d6f40 · 策略 v1 全流量",
    initiator: "zhang.admin",
    createdAt: ago(96),
    updatedAt: ago(95),
    status: "failed",
    steps: [
      done("确认设备与归属（独立设备）", 96),
      done("固化路由策略版本 v1", 96),
      done("预留 CN / 可选固定 IP", 95.8),
      done("签发并核验证书", 95.5),
      {
        name: "写入客户端配置（CCD）",
        status: "failed",
        at: ago(95),
        detail: "客户端配置写入失败（E-CCD-WRITE）：证书可能已签发，但配置下载未开放",
      },
      { name: "回读 PKI / CRL / CCD / 地址", status: "skipped" },
      { name: "开放配置下载", status: "skipped" },
    ],
  },
  {
    id: "op-demo-0025",
    title: "备份校验失败",
    category: "备份",
    target: "演示归档 B-0025",
    initiator: "zhou.yu",
    createdAt: ago(4400),
    updatedAt: ago(4397),
    status: "failed",
    steps: [
      done("获取变更锁", 4400),
      done("一致快照与加密归档", 4399),
      {
        name: "归档校验",
        status: "failed",
        at: ago(4397),
        detail: "校验摘要不一致（E-ARCHIVE-VERIFY）",
      },
    ],
  },
  {
    id: "op-demo-0030",
    title: "停用账号 wu.fan",
    category: "账号",
    target: "wu.fan（吴凡）",
    initiator: "zhang.admin",
    createdAt: ago(2),
    updatedAt: ago(1),
    status: "running",
    steps: [
      done("标记账号为停用，阻止新登录", 2),
      done("撤销 TunnelDeck 会话（2 个）", 1.6),
      { name: "吊销设备证书（1 台）", status: "running", at: ago(1) },
      { name: "发布新 CRL", status: "pending" },
      { name: "断开现有 VPN 连接", status: "pending" },
      { name: "核验：无活动会话、证书已列入 CRL、无在线连接", status: "pending" },
    ],
    sim: { outcome: "success" },
  },
  {
    id: "op-demo-0029",
    title: "应用服务配置变更（全局默认 DNS）",
    category: "服务配置",
    target: "OpenVPN 服务配置 · 版本 v7 → v8",
    initiator: "zhou.yu",
    createdAt: ago(55),
    updatedAt: ago(52),
    status: "manual_recovery_required",
    steps: [
      done("生成配置差异", 55),
      done("预检", 54.5),
      done("应用配置并重载服务", 54),
      {
        name: "健康核验",
        status: "failed",
        at: ago(53),
        detail: "服务在 60 秒内未恢复监听（错误码 E-HEALTH-TIMEOUT）",
      },
      {
        name: "回滚至 v7",
        status: "failed",
        at: ago(52),
        detail: "回滚后核验未通过，系统已停止自动处理（错误码 E-ROLLBACK-VERIFY）",
        rollback: true,
      },
    ],
  },
  {
    id: "op-demo-0028",
    title: "批量重签设备证书（4 台）",
    category: "证书",
    target: "4 台设备",
    initiator: "zhang.admin",
    createdAt: ago(60 * 3),
    updatedAt: ago(60 * 3 - 2),
    status: "partially_failed",
    steps: [
      done("校验目标设备", 180),
      { name: "逐项签发", status: "failed", at: ago(178), detail: "4 项中 3 项成功，1 项失败" },
      { name: "发布新 CRL", status: "done", at: ago(178) },
    ],
    items: [
      { target: "工作站 · 归属 zheng.yi · 默认快照", status: "succeeded" },
      { target: "外包测试机 · 归属 wang.hao · 指定网段（1 个）", status: "succeeded" },
      { target: "办公笔记本 · 归属 li.wei · 默认快照", status: "succeeded" },
      {
        target: "笔记本 · 归属 wu.fan · 默认快照",
        status: "failed",
        message: "账号处于停用流程，已跳过签发",
      },
    ],
  },
  {
    id: "op-demo-0027",
    title: "发布 CRL",
    category: "证书",
    target: "新 PKI · CRL",
    initiator: "zhang.admin",
    createdAt: ago(60 * 9),
    updatedAt: ago(60 * 9 - 1),
    status: "succeeded",
    steps: [
      done("生成 CRL", 540),
      done("分发至 OpenVPN 服务", 539.6),
      done("核验服务已加载新 CRL", 539),
    ],
  },
  {
    id: "op-demo-0026",
    title: "应用网络配置变更（路由下发）",
    category: "网络",
    target: "受管网络配置 · 版本 v3 → v4",
    initiator: "zhou.yu",
    createdAt: ago(60 * 26),
    updatedAt: ago(60 * 26 - 3),
    status: "rolled_back",
    steps: [
      done("生成差异", 1560),
      done("预检", 1559),
      done("应用", 1558.5),
      {
        name: "健康核验",
        status: "failed",
        at: ago(1558),
        detail: "探测目标不可达（错误码 E-PROBE-UNREACHABLE）",
      },
      {
        name: "回滚至 v3",
        status: "done",
        at: ago(1557),
        detail: "回滚完成，核验通过",
        rollback: true,
      },
    ],
  },
];

function advance(op: Operation): Operation {
  if (!op.sim || TERMINAL.includes(op.status)) return op;
  const t = now();
  const steps = op.steps.map((s) => ({ ...s }));
  const items = op.items?.map((i) => ({ ...i }));
  const { outcome, failAt, itemsStep, itemFail = [] } = op.sim;

  if (op.status === "queued") {
    steps[0] = { ...steps[0], status: "running", at: t };
    return { ...op, status: "running", steps, items, updatedAt: t };
  }

  if (op.status === "rollback_running") {
    const i = steps.findIndex((s) => s.status === "running");
    if (outcome === "manual") {
      steps[i] = {
        ...steps[i],
        status: "failed",
        at: t,
        detail: "回滚后核验未通过，系统已停止自动处理（错误码 E-ROLLBACK-VERIFY）",
      };
      return { ...op, status: "manual_recovery_required", steps, updatedAt: t };
    }
    steps[i] = { ...steps[i], status: "done", at: t, detail: "回滚完成，核验通过" };
    return { ...op, status: "rolled_back", steps, updatedAt: t };
  }

  const i = steps.findIndex((s) => s.status === "running");
  if (i < 0) return op;

  const failure = op.checkStep?.(i);
  if (failure) {
    steps[i] = { ...steps[i], status: "failed", at: t, detail: failure };
    for (let k = i + 1; k < steps.length; k++) steps[k].status = "skipped";
    return {
      ...op,
      status: op.category === "恢复" ? "manual_recovery_required" : "failed",
      steps,
      updatedAt: t,
    };
  }

  // 批量逐项执行
  if (items && i === itemsStep) {
    const k = items.findIndex((x) => x.status === "pending" || x.status === "running");
    if (k >= 0) {
      const fail = itemFail.includes(k);
      items[k] = fail
        ? {
            ...items[k],
            status: "failed",
            message: "目标状态不满足执行条件（错误码 E-PRECONDITION）",
          }
        : { ...items[k], status: "succeeded" };
      if (k + 1 < items.length) items[k + 1] = { ...items[k + 1], status: "running" };
      return { ...op, items, steps, updatedAt: t };
    }
    const failed = items.filter((x) => x.status === "failed").length;
    steps[i] = {
      ...steps[i],
      status: failed ? "failed" : "done",
      at: t,
      detail: `${items.length} 项中 ${items.length - failed} 项成功${failed ? `，${failed} 项失败` : ""}`,
    };
  } else if ((outcome === "fail_rollback" || outcome === "manual") && i === failAt) {
    steps[i] = {
      ...steps[i],
      status: "failed",
      at: t,
      detail: op.sim.failDetail ?? "健康核验未通过（错误码 E-HEALTH-TIMEOUT）",
    };
    for (let j = i + 1; j < steps.length; j++) steps[j].status = "skipped";
    steps.push({
      name: `回滚至${op.sim.rollbackTarget ?? "上一版本"}并复验读回与健康状态`,
      status: "running",
      at: t,
      rollback: true,
    });
    return { ...op, status: "rollback_running", steps, updatedAt: t };
  } else {
    steps[i] = { ...steps[i], status: "done", at: t };
  }

  if (i + 1 < steps.length) {
    if (items?.length && i + 1 === itemsStep) items[0].status = "running";
    steps[i + 1] = { ...steps[i + 1], status: "running", at: t };
    return { ...op, steps, items, updatedAt: t };
  }
  const anyFail = items?.some((x) => x.status === "failed");
  const allFail = items?.length && items.every((x) => x.status === "failed");
  return {
    ...op,
    steps,
    items,
    status: allFail ? "failed" : anyFail ? "partially_failed" : "succeeded",
    updatedAt: t,
  };
}

export type SubmitSpec = {
  auditAction?: string;
  auditTarget?: string;
  auditDiff?: string;
  retries?: number;
  parent?: string;
  rollbackTarget?: string;
  failDetail?: string;
  checkStep?: Operation["checkStep"];
  title: string;
  category: string;
  target: string;
  steps: string[];
  items?: string[];
  outcome?: "success" | "fail_rollback" | "manual" | "partial";
  failAt?: number;
  itemsStep?: number;
  itemFail?: number[];
};

type Ctx = {
  ops: Operation[];
  submit: (spec: SubmitSpec, initiator: string, remote?: boolean) => Operation;
  syncRemote: (id: string, patch: Partial<Operation>) => void;
  openOp: (id: string | null) => void;
  openedId: string | null;
  centerOpen: boolean;
  setCenterOpen: (v: boolean) => void;
};
const OpsCtx = createContext<Ctx>(null as unknown as Ctx);

export function OpsProvider({ children }: { children: ReactNode }) {
  const [ops, setOps] = useState<Operation[]>(seedOps);
  const [openedId, setOpenedId] = useState<string | null>(null);
  const [centerOpen, setCenterOpen] = useState(false);
  const ref = useRef(ops);
  ref.current = ops;

  useEffect(() => {
    const h = setInterval(() => {
      if (ref.current.some((o) => o.sim && !TERMINAL.includes(o.status)))
        setOps((xs) => xs.map(advance));
    }, 1400);
    return () => clearInterval(h);
  }, []);

  const submit = (spec: SubmitSpec, initiator: string, remote?: boolean) => {
    const t = now();
    const op: Operation = {
      id: nextId(),
      retries: spec.retries,
      parent: spec.parent,
      title: spec.title,
      checkStep: spec.checkStep,
      category: spec.category,
      target: spec.target,
      initiator,
      createdAt: t,
      updatedAt: t,
      status: "queued",
      steps: spec.steps.map((name) => ({ name, status: "pending" })),
      items: spec.items?.map((target) => ({ target, status: "pending" })),
      sim: remote
        ? undefined
        : {
            rollbackTarget: spec.rollbackTarget,
            failDetail: spec.failDetail,
            outcome: spec.outcome ?? "success",
            failAt: spec.failAt,
            itemsStep: spec.itemsStep,
            itemFail: spec.itemFail,
          },
    };
    setOps((xs) => [op, ...xs]);
    return op;
  };

  const syncRemote = (id: string, patch: Partial<Operation>) => {
    setOps((xs) => xs.map((o) => (o.id === id ? { ...o, ...patch, updatedAt: now() } : o)));
  };

  return (
    <OpsCtx.Provider
      value={{ ops, submit, syncRemote, openOp: setOpenedId, openedId, centerOpen, setCenterOpen }}
    >
      {children}
    </OpsCtx.Provider>
  );
}

export const useOps = () => useContext(OpsCtx);
