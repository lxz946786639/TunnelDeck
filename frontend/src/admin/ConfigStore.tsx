import { createContext, useContext, useState, type ReactNode } from "react";
import { base, prefix, type Kind, type Values, type FieldSpec } from "./configModel";
import { useInventory, now } from "./Inventory";
import { changeLock, useOps, type SubmitSpec } from "../state/ops";
import { useIncidents } from "./incidents";
import { useEffect } from "react";
import { ago } from "../data/mock";
import { useToast } from "../ds/overlay";
export type Version = {
  number: number;
  at: string;
  by: string;
  kind: Kind;
  values: Values;
  diff: string[];
  task?: string;
};
export type Draft = {
  kind: Kind;
  fields: FieldSpec[];
  values: Values;
  target?: number;
  device?: string;
};
export const display = (key: string, value?: string) =>
  key.startsWith("ip:") && value ? prefix + value : value || "未配置";
export function changes(d: Draft, old: Values) {
  return d.fields.filter((f) => (old[f.key] ?? "未配置") !== d.values[f.key]);
}
function useStore() {
  const { run, pending, setDevices } = useInventory(),
    toast = useToast(),
    { ops } = useOps();
  const [demo, enable] = useState(false),
    [draft, save] = useState<Draft | null>(null),
    [failed, fail] = useState(""),
    [readAt, read] = useState(ago(1));
  const [versions, setVersions] = useState<Version[]>(() => [
    {
      number: 2,
      kind: "OpenVPN",
      by: "zhou.yu",
      at: ago(55),
      values: base,
      diff: ["日志级别：警告 → 常规"],
    },
    {
      number: 1,
      kind: "OpenVPN",
      by: "zhang.admin",
      at: ago(1440),
      values: { ...base, log: "警告" },
      diff: ["演示沙箱基线"],
    },
  ]);
  const current = versions[0],
    values = current.values,
    job = pending("managed-config") || changeLock(ops);
  const [measured, updateMeasured] = useState<Values>({ ...base });
  const actual: Values = demo && !failed ? measured : {};
  function sync(v: Values) {
    setDevices((ds) =>
      ds.map((d) => ({ ...d, fixedIp: v["ip:" + d.id] ? prefix + v["ip:" + d.id] : null })),
    );
  }
  function activate() {
    if (failed || job) return;
    if (!demo) sync(values);
    enable(true);
    read(now());
  }
  function apply(d: Draft, outcome: SubmitSpec["outcome"]) {
    if (job || failed || !demo) return;
    const diff = changes(d, values),
      kind = d.kind,
      restart = diff.some((f) => f.restart);
    const title = d.target ? `回滚${kind}至 v${d.target}` : `应用${kind}变更`;
    const steps =
      kind === "地址池 / IP"
        ? [
            "预留新 IP",
            "生成 CCD 候选",
            "原子应用并读回 CCD",
            "核验地址与服务健康",
            "提交数据库",
            "释放旧地址",
          ]
        : kind === "DNS / 路由"
          ? [
              "校验默认策略与允许范围",
              "保存全局默认路由/DNS版本",
              "核验：已签发设备的策略版本未被改写",
            ]
          : kind === "NAT"
          ? [
              "应用 TunnelDeck 专属链规则（不触及其他链）",
              "读回转发状态与自有链",
              "检查转发、服务与 NAT 健康",
            ]
          : [
              "受控应用候选配置",
              restart ? "受控重启 OpenVPN" : "受控重载配置",
              "读回配置，检查 OpenVPN 与 management",
              "核验地址分配与 NAT 健康",
            ];
    const description = diff.map(
      (f) => `${f.label}：${display(f.key, values[f.key])} → ${display(f.key, d.values[f.key])}`,
    );
    const deviceKeys = d.device ? [d.device] : [];
    run(
      ["managed-config", ...deviceKeys],
      {
        title,
        category: kind,
        auditAction:
          kind === "地址池 / IP"
            ? "固定 IP"
            : kind === "OpenVPN"
              ? "服务配置"
              : kind === "DNS / 路由"
                ? "全局默认路由/DNS"
                : kind + "变更",
        auditTarget: kind + " · v" + current.number,
        auditDiff:
          "变更字段：" +
          diff.map((f) => f.key.split(":")[0]).join("、") +
          "；版本 v" +
          current.number +
          " → v" +
          (current.number + 1),
        target: `基线 v${current.number} · ${description.join("；")}`,
        steps: ["复核预检并保存变更前快照", ...steps, "提交版本并记录审计"],
        outcome,
        failAt: kind === "地址池 / IP" ? 4 : steps.length,
        rollbackTarget: `v${current.number}`,
      },
      (op) => {
        if (op.status === "succeeded") {
          setVersions((xs) => [
            {
              number: current.number + 1,
              by: op.initiator,
              at: op.updatedAt,
              values: d.values,
              kind,
              diff: description,
              task: op.id,
            },
            ...xs,
          ]);
          sync(d.values);
          updateMeasured({ ...d.values });
          read(op.updatedAt);
          save(null);
          toast({
            tone: "ok",
            title:
              kind === "DNS / 路由"
                ? `全局默认路由/DNS v${current.number + 1} 已保存，未回写已签发设备`
                : `演示版本 v${current.number + 1} 已通过读回和健康核验`,
          });
        } else if (op.status === "rolled_back") {
          read(op.updatedAt);
          toast({ tone: "warn", title: `应用失败，已回滚至 v${current.number} 并复验` });
        } else if (op.status === "manual_recovery_required") {
          fail(op.id);
          sync({});
          toast({ tone: "bad", title: "回滚复验失败，已生成严重告警" });
        }
      },
    );
  }
  const incidents = useIncidents(ops);
  useEffect(incidents.collect, [ops]);
  return {
    demo,
    activate,
    draft,
    save,
    failed,
    readAt,
    versions,
    current,
    values,
    actual,
    job,
    apply,
    ...incidents,
  };
}
const Ctx = createContext<ReturnType<typeof useStore> | null>(null);
export default function ConfigStore({ children }: { children: ReactNode }) {
  return <Ctx.Provider value={useStore()}>{children}</Ctx.Provider>;
}
export const useConfig = () => useContext(Ctx)!;
