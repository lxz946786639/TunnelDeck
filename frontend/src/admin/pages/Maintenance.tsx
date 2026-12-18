import { useState } from "react";
import { DatabaseBackup, RotateCcw } from "lucide-react";
import { changeLock, TERMINAL, useOps, type Operation } from "../../state/ops";
import { useInventory } from "../Inventory";
import { useConfig } from "../ConfigStore";
import { Banner } from "../../ds/feedback";
import { Modal, ConfirmDialog } from "../../ds/overlay";
import { Card, CardHeader, Button, Field, Select, Checkbox, DescList } from "../../ds/primitives";
import { DataTable } from "../../ds/table";
import { Tag } from "../../ds/status";
import { ago } from "../../data/mock";
import { fmtDateTime } from "../../lib/format";
const components = [
  "PostgreSQL 数据库",
  "新 PKI",
  "CCD",
  "有效 OpenVPN 配置",
  "有效 Compose 配置",
  "网络配置版本",
];
const restoreSteps = [
  "获取维护变更锁，复验归档与版本",
  "保护当前状态并创建快照",
  "恢复 PostgreSQL 数据库",
  "恢复新 PKI",
  "恢复 CCD",
  "恢复 OpenVPN、Compose 与网络配置",
  "核验权限",
  "PKI / CRL 对账",
  "CCD / IP 对账",
  "OpenVPN 健康检查",
  "确认恢复结果并释放变更锁",
];
const restartSteps = [
  "获取变更锁并检查维护条件",
  "受控重启 OpenVPN",
  "检查 OpenVPN 与 management 健康",
  "核验连接采集并释放变更锁",
];
const backupSteps = [
  "取得变更锁",
  "创建数据库与配置一致快照",
  "收集组件清单并加密归档",
  "校验完整性、版本和组件摘要",
  "登记结果并释放变更锁",
];
const seed = [
  {
    id: "B-0027",
    at: ago(132),
    verified: ago(130),
    version: "v2",
    format: 1,
    ok: true,
    parts: components,
    task: "",
  },
  {
    id: "B-0026",
    at: ago(1750),
    verified: ago(1748),
    version: "v1",
    format: 0,
    ok: true,
    parts: components,
    task: "",
  },
  {
    id: "B-0025",
    at: ago(4398),
    verified: ago(4397),
    version: "v1",
    format: 1,
    ok: false,
    parts: components.slice(0, 5),
    task: "op-demo-0025",
  },
];
type Archive = (typeof seed)[number];
const digest = (a: Archive) => `摘要（演示） · 9B4F…${a.id.slice(-4)}`;
export function archives(ops: Operation[]): Archive[] {
  return [
    ...ops
      .filter(
        (o) => o.category === "备份" && !o.id.startsWith("op-demo") && TERMINAL.includes(o.status),
      )
      .map((o) => ({
        id: "B-" + o.id.slice(3),
        at: o.steps[2].at || o.createdAt,
        verified: o.steps[3].at || o.updatedAt,
        version: o.target,
        format: 1,
        ok: o.status === "succeeded",
        parts: components,
        task: o.id,
      })),
    ...seed,
  ];
}
export function MaintenanceAction({
  kind,
  retry,
  archive,
  close,
}: {
  kind: "备份" | "恢复" | "重启";
  retry?: Operation;
  archive?: Archive;
  close: () => void;
}) {
  const { ops } = useOps(),
    { run, sessions, stale, refresh } = useInventory(),
    { current, failed } = useConfig();
  const [confirmed, ask] = useState(false),
    [windowOK, ack] = useState(false),
    [checked, verify] = useState(false),
    [fault, setFault] = useState(-1);
  const restore = kind === "恢复",
    backup = kind === "备份",
    steps = restore ? restoreSteps : backup ? backupSteps : restartSteps;
  const blocked = changeLock(ops)
    ? "已有变更锁，需等待核验或人工处理。"
    : ops.some((o) => !TERMINAL.includes(o.status))
      ? "请等待其他任务完成。"
      : stale
        ? "需先取得新鲜状态快照。"
        : failed && kind === "重启"
          ? "配置异常，请先人工核验。"
          : undefined;
  const tests = [
    { label: "归档完整性与摘要", ok: archive?.ok },
    { label: "归档格式兼容性", ok: archive?.format === 1 },
    { label: "必需组件齐全", ok: components.every((c) => archive?.parts.includes(c)) },
  ];
  const allowed = !restore || (checked && tests.every((t) => t.ok) && windowOK);
  const target = archive?.id || (backup ? `v${current.number}` : "OpenVPN 服务");
  const submit = () => {
    if (blocked || !allowed) return;
    run(
      ["managed-config", "maintenance"],
      {
        title:
          (retry ? "重试 · " : "") +
          (restore ? "恢复归档 " + target : backup ? "执行一致性备份" : "受控重启 OpenVPN"),
        category: kind,
        auditTarget: target,
        auditDiff: restore
          ? "恢复后对账与健康核验通过"
          : backup
            ? "已生成加密归档并核验摘要"
            : "重启后健康核验通过",
        target,
        steps,
        parent: retry?.id,
        retries: retry ? (retry.retries ?? 0) + 1 : 0,
        checkStep: (i) =>
          i === fault
            ? `演示核验未通过（E-${restore ? "RESTORE" : backup ? "ARCHIVE" : "HEALTH"}-VERIFY）`
            : undefined,
      },
      (o) => {
        if (!backup && o.status === "succeeded") refresh();
      },
    );
    close();
  };
  return (
    <>
      {!confirmed && (
        <Modal
          open
          onClose={close}
          title={kind + " · " + target}
          desc="仅模拟流程，不读写真实文件或服务。"
          footer={
            <>
              <Button onClick={close}>取消</Button>
              <Button variant="primary" disabled={!!blocked || !allowed} onClick={() => ask(true)}>
                下一步：确认影响
              </Button>
            </>
          }
        >
          <div className="space-y-4">
            {blocked && <Banner tone="warn">{blocked}</Banner>}
            {archive && (
              <>
                <p>
                  {digest(archive)} · 网络版本 {archive.version}
                </p>
                <Button onClick={() => verify(true)}>验证归档</Button>
                {checked &&
                  tests.map((t) => (
                    <div key={t.label} className="flex justify-between">
                      {t.label}
                      <Tag tone={t.ok ? "ok" : "bad"}>{t.ok ? "通过" : "不通过"}</Tag>
                    </div>
                  ))}
                <Checkbox
                  disabled={!checked || !tests.every((t) => t.ok)}
                  checked={windowOK}
                  onChange={ack}
                  label="已确认当前处于批准的维护窗口，允许服务中断"
                />
              </>
            )}
            <p className="text-sm leading-6 text-ink-2">{steps.join(" → ")}</p>
            <Field label="评审演示 · 核验结果">
              <Select value={fault} onChange={(e) => setFault(+e.target.value)}>
                <option value={-1}>全部通过</option>
                {steps.map(
                  (s, i) =>
                    (restore ? i > 0 && i < 10 : backup ? i === 3 : i === 2) && (
                      <option key={s} value={i}>
                        {s}失败
                      </option>
                    ),
                )}
              </Select>
            </Field>
          </div>
        </Modal>
      )}
      <ConfirmDialog
        open={confirmed}
        blocked={blocked}
        spec={{
          title: restore ? "二次确认恢复归档" : "确认" + kind,
          target,
          impact: restore
            ? [
                "先保护当前状态，再覆盖数据库、新 PKI、CCD 和配置。",
                "任一步失败即停止，并保留变更锁转人工恢复。",
              ]
            : backup
              ? ["锁定变更，建立一致快照并校验加密归档。"]
              : ["服务恢复后还需通过健康与采集检查。"],
          interruption: backup
            ? "备份期间暂不能提交其他变更。"
            : `当前 ${sessions.filter((c) => !c.endedAt).length} 条会话可能中断，客户端可能需要重新连接。`,
          danger: !backup,
          requireText: restore ? target : undefined,
          confirmLabel: "提交" + kind + "任务",
        }}
        onConfirm={submit}
        onCancel={() => ask(false)}
      />
    </>
  );
}
export default function Backups() {
  const { ops, openOp } = useOps(),
    [detail, view] = useState<Archive>(),
    [action, act] = useState<Archive | "备份">();
  return (
    <>
      <Banner tone="neutral">
        保留期、异地副本、密钥托管、RPO / RTO：待确认。仅展示脱敏元数据，不提供归档下载。
      </Banner>
      <Card>
        <CardHeader
          title="备份记录"
          extra={
            <Button
              variant="primary"
              icon={<DatabaseBackup size={15} />}
              onClick={() => act("备份")}
            >
              执行备份
            </Button>
          }
        />
        <DataTable
          rows={archives(ops)}
          rowKey={(a) => a.id}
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
              title: "生成 / 校验时间",
              render: (a) => (
                <>
                  {fmtDateTime(a.at)}
                  <p className="text-xs text-ink-3">{fmtDateTime(a.verified)}</p>
                </>
              ),
            },
            { key: "version", title: "网络版本" },
            {
              key: "parts",
              title: "组件 / 摘要",
              render: (a) => (
                <button className="text-left text-brand" onClick={() => view(a)}>
                  {a.parts.length} / 6 项<p className="text-xs text-ink-2">{digest(a)}</p>
                </button>
              ),
            },
            { key: "enc", title: "加密", render: () => "已加密" },
            {
              key: "ok",
              title: "归档结果",
              render: (a) => <Tag tone={a.ok ? "ok" : "bad"}>{a.ok ? "校验通过" : "校验失败"}</Tag>,
            },
            {
              key: "act",
              title: "操作",
              render: (a) => (
                <Button size="sm" icon={<RotateCcw size={14} />} onClick={() => act(a)}>
                  验证与恢复
                </Button>
              ),
            },
          ]}
        />
      </Card>
      {detail && (
        <Modal
          open
          title={"归档清单 · " + detail.id}
          onClose={() => view(undefined)}
          footer={
            detail.task && (
              <Button
                onClick={() => {
                  openOp(detail.task);
                  view(undefined);
                }}
              >
                关联任务
              </Button>
            )
          }
        >
          <DescList
            items={components.map((label) => ({
              label,
              value: detail.parts.includes(label) ? "已归档" : "缺失",
            }))}
          />
        </Modal>
      )}
      {action && (
        <MaintenanceAction
          kind={action === "备份" ? "备份" : "恢复"}
          archive={action === "备份" ? undefined : action}
          close={() => act(undefined)}
        />
      )}
    </>
  );
}
