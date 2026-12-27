import { useMemo, useState, type ReactNode } from "react";
import { Ban, Download, Plus, RefreshCw, Trash2, UserRoundX } from "lucide-react";
import {
  Button,
  Card,
  CardHeader,
  Checkbox,
  DescList,
  Field,
  IconButton,
  Input,
  Mono,
  PageHeader,
  PasswordInput,
  SearchInput,
  Segmented,
  Select,
  Tabs,
  Textarea,
} from "../../ds/primitives";
import {
  Bytes,
  Freshness,
  OpStatusTag,
  Tag,
  Unverified,
  accountStatusMeta,
  certStatusMeta,
  opStatusMeta,
  severityMeta,
  type OpStatus,
} from "../../ds/status";
import { Banner, EmptyState, ErrorState, ForbiddenState, LoadingBlock } from "../../ds/feedback";
import { ConfirmDialog, Drawer, Modal, useToast, type ConfirmSpec } from "../../ds/overlay";
import { BulkBar, DataTable, FilterBar } from "../../ds/table";
import { TaskItems, TaskSteps } from "../../ds/task";
import { fmtDateTime } from "../../lib/format";

/** 组件规范页只展示设计系统自身的令牌与组件示例，不产生任何业务数据或任务。 */
function Section({
  id,
  title,
  desc,
  children,
}: {
  id: string;
  title: string;
  desc?: string;
  children: ReactNode;
}) {
  return (
    <Card className="mb-4">
      <CardHeader title={title} desc={desc} />
      <div id={id} className="p-4">
        {children}
      </div>
    </Card>
  );
}

const swatches = [
  { name: "canvas", hex: "#F4F5F7", use: "页面背景" },
  { name: "surface", hex: "#FFFFFF", use: "卡片 / 表格" },
  { name: "line", hex: "#E3E6EB", use: "分隔线" },
  { name: "ink", hex: "#1D2129", use: "主要文字" },
  { name: "ink-2", hex: "#4E5561", use: "次要文字" },
  { name: "ink-3", hex: "#8A919C", use: "辅助文字" },
  { name: "brand", hex: "#2458D6", use: "主操作 / 链接 / 选中" },
  { name: "ok", hex: "#1F8A4C", use: "正常 / 成功" },
  { name: "warn", hex: "#A86400", use: "警告 / 过期 / 待核实" },
  { name: "bad", hex: "#C43B3B", use: "故障 / 危险操作" },
  { name: "unk", hex: "#6B7280", use: "未知 / 未配置 / 停用" },
  { name: "sidebar", hex: "#16202F", use: "管理台侧栏" },
];

const ago = (hours: number) => new Date(Date.now() - hours * 3600000).toISOString();

type DemoUser = {
  id: string;
  login: string;
  displayName: string;
  role: string;
  accountType: string;
  status: keyof typeof accountStatusMeta;
  lastLoginAt: string | null;
  expiresAt?: string;
};

export default function DesignSystem() {
  const toast = useToast();
  const [tab, setTab] = useState<"a" | "b" | "c">("a");
  const [seg, setSeg] = useState<"24h" | "7d" | "30d">("24h");
  const [modal, setModal] = useState(false);
  const [drawer, setDrawer] = useState(false);
  const [confirm, setConfirm] = useState<ConfirmSpec | null>(null);
  const [q, setQ] = useState("");
  const [role, setRole] = useState("");
  const [sel, setSel] = useState<string[]>([]);
  const [chk, setChk] = useState(true);
  const [name, setName] = useState("");
  const [nameErr, setNameErr] = useState<string | null>(null);

  const demoUsers: DemoUser[] = useMemo(
    () => [
      {
        id: "u1",
        login: "li.wei",
        displayName: "李伟",
        role: "admin",
        accountType: "long",
        status: "active",
        lastLoginAt: ago(3),
      },
      {
        id: "u2",
        login: "wu.fan",
        displayName: "吴凡",
        role: "user",
        accountType: "temp",
        status: "expiring",
        lastLoginAt: ago(26),
        expiresAt: ago(-168),
      },
      {
        id: "u3",
        login: "zheng.yi",
        displayName: "郑毅",
        role: "user",
        accountType: "long",
        status: "disabled",
        lastLoginAt: ago(72),
      },
      {
        id: "u4",
        login: "sun.lei",
        displayName: "孙磊",
        role: "user",
        accountType: "long",
        status: "first_login",
        lastLoginAt: null,
      },
    ],
    [],
  );

  const rows = useMemo(
    () =>
      demoUsers.filter(
        (u) =>
          (!role || u.role === role) && (!q || u.login.includes(q) || u.displayName.includes(q)),
      ),
    [demoUsers, q, role],
  );

  return (
    <>
      <PageHeader
        title="组件规范"
        desc="TunnelDeck 共享设计系统：令牌、组件与交互模式。所有页面均复用此处组件；本页仅为规范示例，不创建任何业务数据或任务。"
      />

      <Section
        id="color"
        title="颜色令牌"
        desc="浅色中性背景、深色文字、蓝色主操作；绿 / 琥珀 / 红只用于明确状态，灰色虚线表示未知或未配置。"
      >
        <div className="grid grid-cols-6 gap-3">
          {swatches.map((s) => (
            <div key={s.name} className="overflow-hidden rounded-md border border-line">
              <div className="h-12" style={{ background: s.hex }} />
              <div className="px-2 py-1.5">
                <p className="text-xs font-medium">{s.name}</p>
                <p className="font-mono text-[11px] text-ink-3">{s.hex}</p>
                <p className="text-[11px] text-ink-2">{s.use}</p>
              </div>
            </div>
          ))}
        </div>
      </Section>

      <div className="grid grid-cols-2 gap-4">
        <Section
          id="type"
          title="字体与排版"
          desc="Inter + 系统中文字体；数字等宽对齐；标识符使用 JetBrains Mono。"
        >
          <div className="space-y-2.5">
            <p className="text-xl font-semibold">页面标题 20 / 600</p>
            <p className="text-[15px] font-semibold">卡片标题 15 / 600</p>
            <p className="text-sm">正文 / 表单 14 / 400</p>
            <p className="text-[13px]">表格单元格 13 / 400</p>
            <p className="text-xs text-ink-3">辅助说明 12 / 400</p>
            <p>
              <Mono>td-dev-8f3c21a7 · 5E:1A:9C:03:7B:44:D2:10 · op-20250612-0031</Mono>
            </p>
            <p className="text-xs text-ink-2">
              日期时间：{fmtDateTime(ago(5), true)}（UTC+08:00）· 流量：
              <Bytes value={1482331905} />
              （悬停查看精确字节）
            </p>
          </div>
        </Section>
        <Section
          id="space"
          title="间距、圆角与阴影"
          desc="4px 基础网格；圆角 4 / 6 / 8；阴影仅用于浮层。"
        >
          <div className="flex items-end gap-3">
            {[4, 8, 12, 16, 24, 32].map((n) => (
              <div key={n} className="text-center">
                <div className="bg-brand-line" style={{ width: n, height: n }} />
                <p className="mt-1 text-[11px] text-ink-3">{n}</p>
              </div>
            ))}
          </div>
          <div className="mt-4 flex gap-3">
            <div className="flex h-14 flex-1 items-center justify-center rounded-sm border border-line text-xs text-ink-2">
              sm 4 · 标签
            </div>
            <div className="flex h-14 flex-1 items-center justify-center rounded-md border border-line text-xs text-ink-2">
              md 6 · 控件
            </div>
            <div className="flex h-14 flex-1 items-center justify-center rounded-lg border border-line shadow-card text-xs text-ink-2">
              lg 8 · 卡片
            </div>
            <div className="flex h-14 flex-1 items-center justify-center rounded-lg bg-surface shadow-pop text-xs text-ink-2">
              浮层阴影
            </div>
          </div>
        </Section>
      </div>

      <Section
        id="btn"
        title="按钮"
        desc="每个视图最多一个主按钮；危险操作使用红色并必须经过确认弹窗。"
      >
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="primary" icon={<Plus className="size-3.5" />}>
            新建账号
          </Button>
          <Button>次要操作</Button>
          <Button variant="ghost">文字按钮</Button>
          <Button variant="danger" icon={<Ban className="size-3.5" />}>
            吊销证书
          </Button>
          <Button variant="danger-outline">停用账号</Button>
          <Button variant="link">查看详情</Button>
          <Button loading>提交中</Button>
          <Button disabled>不可用</Button>
          <IconButton label="刷新">
            <RefreshCw className="size-4" />
          </IconButton>
          <span className="mx-2 h-6 w-px bg-line" />
          <Button size="sm">小号 28</Button>
          <Button size="md">中号 32</Button>
          <Button size="lg">大号 40</Button>
        </div>
      </Section>

      <Section
        id="form"
        title="表单控件"
        desc="标签在上，必填用 * 标记；错误信息紧随字段，并在提交时统一校验。"
      >
        <div className="grid grid-cols-3 gap-4">
          <Field label="证书名称" required error={nameErr} hint="2–20 个字符，仅本人可见">
            <Input
              value={name}
              invalid={!!nameErr}
              onChange={(e) => setName(e.target.value)}
              placeholder="例如：办公笔记本"
            />
          </Field>
          <Field label="账号类型" hint="临时账号默认 7 天后到期">
            <Select defaultValue="long">
              <option value="long">长期账号</option>
              <option value="temp">临时账号</option>
            </Select>
          </Field>
          <Field label="登录密码">
            <PasswordInput placeholder="请输入" />
          </Field>
          <Field label="搜索">
            <SearchInput value={q} onChange={setQ} placeholder="登录名 / 显示名" />
          </Field>
          <Field label="申请说明">
            <Textarea placeholder="说明用途，便于管理员审批" rows={2} />
          </Field>
          <div className="flex flex-col gap-3 pt-6">
            <Checkbox checked={chk} onChange={setChk} label="我已了解影响" />
            <Checkbox checked={false} disabled onChange={() => {}} label="不可用选项" />
            <Button
              size="sm"
              className="self-start"
              onClick={() => setNameErr(name.trim().length < 2 ? "证书名称至少 2 个字符" : null)}
            >
              校验示例
            </Button>
          </div>
        </div>
      </Section>

      <Section
        id="tags"
        title="状态标签与数据新鲜度"
        desc="颜色 + 图标 + 文字三重表达；未经核实的部署事实明确标注。"
      >
        <div className="space-y-4">
          <Row label="任务状态">
            {(Object.keys(opStatusMeta) as OpStatus[]).map((s) => (
              <OpStatusTag key={s} status={s} />
            ))}
          </Row>
          <Row label="账号状态">
            {Object.entries(accountStatusMeta).map(([k, m]) => (
              <Tag key={k} tone={m.tone} icon={m.icon}>
                {m.label}
              </Tag>
            ))}
          </Row>
          <Row label="证书状态">
            {Object.entries(certStatusMeta).map(([k, m]) => (
              <Tag key={k} tone={m.tone} icon={m.icon}>
                {m.label}
              </Tag>
            ))}
          </Row>
          <Row label="告警级别">
            {Object.entries(severityMeta).map(([k, m]) => (
              <Tag key={k} tone={m.tone}>
                {m.label}
              </Tag>
            ))}
          </Row>
          <Row label="部署事实">
            <Unverified kind="待核实" note="需现场确认" />
            <Unverified kind="未配置" />
            <Unverified kind="未知" />
          </Row>
          <Row label="新鲜度">
            <Freshness at={ago(0.5)} />
            <Freshness at={ago(16)} />
            <Freshness at={ago(60)} unavailable />
          </Row>
        </div>
      </Section>

      <Section
        id="table"
        title="表格、筛选、分页与批量操作"
        desc="13px 单元格、可排序列、行点击打开详情；批量操作逐项显示结果。"
      >
        <Card className="overflow-hidden">
          <FilterBar
            actions={
              <Button size="sm" icon={<Download className="size-3.5" />}>
                导出
              </Button>
            }
          >
            <SearchInput className="w-56" value={q} onChange={setQ} placeholder="登录名 / 显示名" />
            <Select
              className="w-32"
              value={role}
              onChange={(e) => setRole(e.target.value)}
              aria-label="角色"
            >
              <option value="">全部角色</option>
              <option value="admin">admin</option>
              <option value="user">user</option>
            </Select>
            {(q || role) && (
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setQ("");
                  setRole("");
                }}
              >
                重置
              </Button>
            )}
          </FilterBar>
          <BulkBar count={sel.length} onClear={() => setSel([])}>
            <Button
              size="sm"
              variant="danger-outline"
              icon={<UserRoundX className="size-3.5" />}
              onClick={() =>
                setConfirm({
                  title: `批量停用 ${sel.length} 个账号`,
                  target: demoUsers
                    .filter((u) => sel.includes(u.id))
                    .map((u) => u.login)
                    .join("、"),
                  impact: [
                    "撤销这些账号的 TunnelDeck 登录会话",
                    "吊销其全部证书并发布新 CRL",
                    "断开其当前 VPN 连接",
                  ],
                  interruption:
                    "相关用户的 VPN 连接将被断开，且无法重新连接，直至账号恢复并重新签发证书。",
                  confirmLabel: "提交停用任务",
                  danger: true,
                  requireText: "停用",
                  note: "规范示例：不会创建任何真实任务。",
                })
              }
            >
              停用
            </Button>
          </BulkBar>
          <DataTable<DemoUser>
            rows={rows}
            rowKey={(u) => u.id}
            selectable
            selected={sel}
            onSelectedChange={setSel}
            pageSize={5}
            onRowClick={() => setDrawer(true)}
            defaultSort={{ key: "login", dir: "asc" }}
            columns={[
              {
                key: "login",
                title: "登录名",
                sortValue: (u) => u.login,
                render: (u) => <Mono>{u.login}</Mono>,
              },
              { key: "displayName", title: "显示名", sortValue: (u) => u.displayName },
              {
                key: "role",
                title: "角色",
                render: (u) => (
                  <Tag tone={u.role === "admin" ? "brand" : "neutral"} noIcon>
                    {u.role}
                  </Tag>
                ),
              },
              {
                key: "type",
                title: "账号类型",
                render: (u) =>
                  u.accountType === "temp" ? `临时 · ${fmtDateTime(u.expiresAt)} 到期` : "长期",
              },
              {
                key: "status",
                title: "状态",
                render: (u) => {
                  const m = accountStatusMeta[u.status];
                  return (
                    <Tag tone={m.tone} icon={m.icon}>
                      {m.label}
                    </Tag>
                  );
                },
              },
              {
                key: "last",
                title: "最近登录",
                align: "right",
                sortValue: (u) => u.lastLoginAt ?? "",
                render: (u) => (
                  <span className="text-ink-2">
                    {u.lastLoginAt ? fmtDateTime(u.lastLoginAt) : "从未登录"}
                  </span>
                ),
              },
            ]}
          />
        </Card>
      </Section>

      <div className="grid grid-cols-2 gap-4">
        <Section id="tabs" title="标签页与分段控件">
          <Tabs
            value={tab}
            onChange={setTab}
            tabs={[
              { key: "a", label: "全部", count: 12 },
              { key: "b", label: "有效", count: 9 },
              { key: "c", label: "已吊销" },
            ]}
          />
          <div className="mt-4">
            <Segmented
              value={seg}
              onChange={setSeg}
              options={[
                { key: "24h", label: "24 小时" },
                { key: "7d", label: "7 天" },
                { key: "30d", label: "30 天" },
              ]}
            />
          </div>
        </Section>
        <Section id="overlay" title="弹窗、抽屉与通知">
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => setModal(true)}>普通弹窗</Button>
            <Button
              variant="danger-outline"
              icon={<Trash2 className="size-3.5" />}
              onClick={() =>
                setConfirm({
                  title: "吊销证书",
                  target: (
                    <DescList
                      cols={2}
                      items={[
                        { label: "证书", value: "办公笔记本（li.wei）" },
                        { label: "证书 CN", value: <Mono>td-dev-8f3c21a7</Mono> },
                      ]}
                    />
                  ),
                  impact: ["证书将列入 CRL，证书无法再建立新连接", "证书当前连接将被断开"],
                  interruption: "该证书上的 VPN 连接会立即中断。",
                  confirmLabel: "提交吊销任务",
                  danger: true,
                  requireText: "td-dev-8f3c21a7",
                })
              }
            >
              危险确认
            </Button>
            <Button onClick={() => setDrawer(true)}>详情抽屉</Button>
            <Button onClick={() => toast({ tone: "ok", title: "证书名称已保存" })}>成功通知</Button>
            <Button
              onClick={() =>
                toast({
                  tone: "bad",
                  title: "保存失败",
                  desc: "服务暂时不可用（请求编号 req-7f3a91c2）。",
                })
              }
            >
              失败通知
            </Button>
          </div>
        </Section>
      </div>

      <Section
        id="task"
        title="任务进度"
        desc="高权限与长时间操作创建 operation 任务：受理 → 分步执行 → 核验；失败时回滚或转人工恢复。以下为示例步骤形态。"
      >
        <div className="grid grid-cols-3 gap-4">
          <Card className="p-4">
            <p className="mb-3 text-xs font-medium text-ink-3">执行中</p>
            <TaskSteps
              steps={[
                { name: "撤销会话", status: "done", at: ago(2) },
                { name: "吊销证书", status: "running", at: ago(1) },
                { name: "断开连接", status: "pending" },
                { name: "核验", status: "pending" },
              ]}
            />
          </Card>
          <Card className="p-4">
            <p className="mb-3 text-xs font-medium text-ink-3">需人工恢复</p>
            <TaskSteps
              steps={[
                { name: "应用", status: "done", at: ago(5) },
                {
                  name: "健康核验",
                  status: "failed",
                  at: ago(4),
                  detail: "服务未恢复监听（E-HEALTH-TIMEOUT）",
                },
                {
                  name: "回滚至 v7",
                  status: "failed",
                  at: ago(3),
                  detail: "回滚后核验未通过（E-ROLLBACK-VERIFY）",
                  rollback: true,
                },
              ]}
            />
          </Card>
          <Card className="p-4">
            <p className="mb-3 text-xs font-medium text-ink-3">批量 · 部分失败</p>
            <TaskItems
              items={[
                { target: "li.wei", status: "succeeded" },
                { target: "wu.fan", status: "failed", message: "账号处于停用流程" },
                { target: "zheng.yi", status: "running" },
              ]}
            />
          </Card>
        </div>
      </Section>

      <Section
        id="feedback"
        title="反馈状态"
        desc="加载、无数据、请求失败、权限不足与提示条。错误信息不包含密钥、命令或路径。"
      >
        <div className="mb-4 grid grid-cols-2 gap-3">
          <Banner tone="info" title="提示">
            任务已受理，受理不代表已生效。
          </Banner>
          <Banner tone="warn" title="数据已过期">
            连接采集超时，下方显示最后一次采集时间。
          </Banner>
          <Banner tone="bad" title="需要人工恢复">
            自动回滚未通过核验。
          </Banner>
          <Banner tone="ok" title="核验通过">
            服务已加载新 CRL。
          </Banner>
        </div>
        <div className="grid grid-cols-4 gap-3">
          <Card>
            <LoadingBlock rows={4} />
          </Card>
          <Card>
            <EmptyState compact desc="调整筛选条件后重试" />
          </Card>
          <Card>
            <ErrorState compact requestId="req-7f3a91c2" onRetry={() => {}} />
          </Card>
          <Card>
            <div className="scale-90">
              <ForbiddenState desc="当前账号无权访问。" />
            </div>
          </Card>
        </div>
      </Section>

      <Modal
        open={modal}
        onClose={() => setModal(false)}
        title="修改证书名称"
        desc="证书名称仅用于识别，不会改变证书 CN。"
        footer={
          <>
            <Button onClick={() => setModal(false)}>取消</Button>
            <Button
              variant="primary"
              onClick={() => {
                setModal(false);
                toast({ tone: "ok", title: "已保存" });
              }}
            >
              保存
            </Button>
          </>
        }
      >
        <Field label="证书名称" required>
          <Input defaultValue="办公笔记本" />
        </Field>
      </Modal>
      <Drawer
        open={drawer}
        onClose={() => setDrawer(false)}
        title="详情抽屉"
        subtitle="用于查看对象详情，不离开列表上下文"
      >
        <DescList
          items={[
            { label: "登录名", value: <Mono>li.wei</Mono> },
            { label: "显示名", value: "李伟" },
            { label: "角色", value: "user" },
            { label: "状态", value: <Tag tone="ok">正常</Tag> },
          ]}
        />
      </Drawer>
      <ConfirmDialog
        open={!!confirm}
        spec={confirm}
        onCancel={() => setConfirm(null)}
        onConfirm={() => {
          toast({
            tone: "info",
            title: "规范示例",
            desc: "本页面仅展示交互形态，不会创建任何任务。",
          });
          setConfirm(null);
        }}
      />
    </>
  );
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-start gap-4">
      <p className="w-20 shrink-0 pt-0.5 text-xs text-ink-3">{label}</p>
      <div className="flex flex-wrap items-center gap-2">{children}</div>
    </div>
  );
}
