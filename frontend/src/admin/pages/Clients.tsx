import { useRef, useState } from "react";
import { uuid } from "../../lib/uuid";
import { Plus, Package, ExternalLink } from "lucide-react";
import {
  Button,
  Card,
  Field,
  Input,
  Select,
  Textarea,
  DescList,
  SearchInput,
} from "../../ds/primitives";
import { Banner } from "../../ds/feedback";
import { Modal, Drawer, ConfirmDialog } from "../../ds/overlay";
import { Bytes, Tag, OpStatusTag } from "../../ds/status";
import { DataTable, FilterBar } from "../../ds/table";
import { type Client, useClients, saveClient, validLink } from "../../state/system";
import { useInventory, Filter } from "../Inventory";
import { useSession } from "../../state/session";
import { useProtoState } from "../../state/proto";
import { useOps } from "../../state/ops";
import { fmtDateTime } from "../../lib/format";
const platforms = ["Windows", "macOS", "Linux", "Android", "iOS", "iOS / Android"];
const badge = (c: Client) => (
  <Tag tone={c.status === "已发布" ? "ok" : c.status === "草稿" ? "brand" : "neutral"}>
    {c.status}
  </Tag>
);
const label = (c: Client) => `${c.platform} · ${c.version}`;
type Change = { next: Client; action: string; previous?: Client };
export default function Clients() {
  const clients = useClients(),
    { session } = useSession(),
    { state, setState } = useProtoState(),
    { pending, run } = useInventory(),
    { openOp } = useOps();
  const [q, Q] = useState(""),
    [platform, P] = useState(""),
    [status, S] = useState(""),
    [draft, edit] = useState<Client>(),
    [detail, view] = useState<Client>(),
    [change, ask] = useState<Change>(),
    [error, warn] = useState(""),
    [busy, loading] = useState(false);
  const ticket = useRef(0);
  const rows = clients.filter(
    (c) =>
      (!status || status === c.status) &&
      (!platform || platform === c.platform) &&
      (c.name + label(c)).toLowerCase().includes(q.trim().toLowerCase()),
  );
  function start(c?: Client) {
    warn("");
    loading(false);
    ticket.current++;
    edit(
      c || {
        id: uuid(),
        name: "",
        version: "",
        platform: "Windows",
        kind: "package",
        url: "",
        description: "",
        creator: session!.login,
        status: "草稿",
        sha: "",
      },
    );
  }
  function patch(fields: Partial<Client>) {
    warn("");
    edit((x) => x && { ...x, ...fields });
  }
  async function digest(file?: File) {
    const id = ++ticket.current;
    patch({ sha: "", size: undefined });
    loading(false);
    if (!file) return;
    if (
      !/\.(exe|msi|pkg|dmg|deb|rpm|apk|zip|ipa|appimage)$/i.test(file.name) ||
      !file.size ||
      file.size > 128 * 1024 ** 2
    )
      return warn("请选择有效安装包或 ZIP，大小不超过 128 MiB。");
    loading(true);
    try {
      const arrayBuffer = await file.arrayBuffer();
      if (typeof crypto !== "undefined" && crypto.subtle) {
        const buffer = await crypto.subtle.digest("SHA-256", arrayBuffer);
        if (ticket.current === id)
          patch({
            size: file.size,
            sha: Array.from(new Uint8Array(buffer), (n) => n.toString(16).padStart(2, "0")).join(""),
          });
      } else if (ticket.current === id) {
        patch({ size: file.size, sha: "" });
      }
    } catch {
      if (ticket.current === id) warn("无法计算文件摘要，请重新选择。");
    } finally {
      if (ticket.current === id) loading(false);
    }
  }
  function save() {
    if (!draft) return;
    const next: Client = {
      ...draft,
      name: draft.name.trim(),
      version: draft.version.trim(),
      url: draft.url.trim(),
      description: draft.description.trim(),
      sha: draft.sha.trim().toLowerCase(),
      status: "草稿",
      publishedAt: undefined,
    };
    const previous = clients.find((x) => x.id === next.id);
    if (!next.name || !next.description || !/^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,31}$/.test(next.version))
      return warn("请填写名称、说明和有效版本号（字母、数字、点、短横线、加号或下划线）。");
    if (next.kind === "link" && !validLink(next.url))
      return warn("请填写有效的 HTTPS 地址，不得包含身份信息、查询参数或片段。");
    if (next.kind === "package" && !next.size) return warn("请先选择安装包。");
    if (!/^[a-f0-9]{64}$/.test(next.sha)) return warn("SHA-256 必须是 64 位十六进制摘要。");
    if (
      clients.some(
        (x) =>
          x.id !== next.id &&
          x.platform === next.platform &&
          x.version === next.version &&
          x.name === next.name,
      )
    )
      return warn("该平台已有同名同版本的安装包。");
    ask({
      next,
      previous,
      action:
        next.kind === "package" && previous?.sha !== next.sha
          ? "上传安装包"
          : next.kind === "link" && previous?.url !== next.url
            ? previous
              ? "修改外链"
              : "添加外链"
            : "编辑安装包",
    });
  }
  function submit() {
    if (!change) return;
    const { action, next, previous } = change;
    const op = run(
      ["client:" + next.id, "client-release"],
      {
        title: action + " · " + label(next),
        target: label(next),
        category: "客户端安装包",
        auditAction: action,
        auditTarget: label(next),
        auditDiff: `${previous?.status || "新增"} → ${next.status}；${next.kind === "link" ? "HTTPS 外链" : "上传包"}；摘要 ${next.sha.slice(0, 10)}…`,
        steps: ["核对平台、版本、来源与摘要格式", action, "核验门户可见性并追加审计"],
      },
      (done) => {
        if (done.status === "succeeded")
          saveClient({
            ...next,
            publishedAt: next.status === "已发布" ? done.updatedAt : undefined,
          });
      },
    );
    if (op) {
      Q("");
      S("");
      P("");
      edit(undefined);
      view(undefined);
    }
    ask(undefined);
  }
  const job = pending("client-release");
  const removing = change?.previous?.status === "已发布" && change.next.status !== "已发布";
  return (
    <div className="space-y-4">
      <Banner tone="neutral">
        门户仅展示已发布的客户端。原型只保留文件元数据和摘要，不上传、执行或分发文件。
      </Banner>
      <Card>
        <FilterBar
          actions={
            job ? (
              <button onClick={() => openOp(job.id)}>
                <OpStatusTag status={job.status} />
              </button>
            ) : (
              <Button variant="primary" icon={<Plus size={15} />} onClick={() => start()}>
                新增安装包
              </Button>
            )
          }
        >
          <SearchInput placeholder="搜索名称或版本" value={q} onChange={Q} />
          <Filter label="全部平台" options={platforms} value={platform} set={P} />
          <Filter label="全部状态" options={["草稿", "已发布", "已撤回"]} value={status} set={S} />
          <Button
            variant="ghost"
            onClick={() => {
              Q("");
              P("");
              S("");
            }}
          >
            重置
          </Button>
        </FilterBar>
        <DataTable
          rows={rows}
          state={state === "stale" || state === "normal" ? "ready" : state}
          onRetry={() => setState("normal")}
          rowKey={(c) => c.id}
          pageSize={10}
          onRowClick={view}
          columns={[
            {
              key: "name",
              title: "客户端",
              render: (c) => (
                <button className="flex items-center gap-2 font-medium text-brand">
                  {c.kind === "link" ? <ExternalLink size={16} /> : <Package size={16} />}
                  {c.name}
                </button>
              ),
            },
            { key: "platform", title: "平台" },
            { key: "version", title: "版本" },
            {
              key: "sha",
              title: "SHA-256",
              render: (c) => (
                <span className="font-mono text-xs">
                  {c.sha.slice(0, 8)}…{c.sha.slice(-6)}
                </span>
              ),
            },
            { key: "status", title: "状态", render: badge },
            { key: "creator", title: "创建者" },
            {
              key: "actions",
              title: "操作",
              render: (c) => (
                <div className="flex gap-2" onClick={(e) => e.stopPropagation()}>
                  <Button size="sm" disabled={!!job} onClick={() => start(c)}>
                    编辑
                  </Button>
                  {c.status === "已发布" ? (
                    <Button
                      variant="danger-outline"
                      size="sm"
                      disabled={!!job}
                      onClick={() =>
                        ask({ action: "撤回安装包", previous: c, next: { ...c, status: "已撤回" } })
                      }
                    >
                      撤回
                    </Button>
                  ) : (
                    <Button
                      variant="primary"
                      size="sm"
                      disabled={!!job}
                      onClick={() =>
                        ask({ action: "发布安装包", previous: c, next: { ...c, status: "已发布" } })
                      }
                    >
                      发布
                    </Button>
                  )}
                </div>
              ),
            },
          ]}
        />
      </Card>
      {detail && (
        <Drawer open onClose={() => view(undefined)} title={detail.name} subtitle={badge(detail)}>
          <DescList
            items={[
              { label: "平台", value: detail.platform },
              { label: "版本", value: detail.version },
              { label: "创建者", value: detail.creator },
              { label: "发布时间", value: fmtDateTime(detail.publishedAt) },
              {
                label: "获取方式",
                value: detail.kind === "link" ? detail.url : <Bytes value={detail.size} />,
              },
              { label: "说明", value: detail.description },
              {
                label: "SHA-256",
                value: <span className="break-all font-mono text-xs">{detail.sha}</span>,
              },
            ]}
          />
        </Drawer>
      )}
      {draft && (
        <Modal
          open
          onClose={() => {
            ticket.current++;
            edit(undefined);
          }}
          title="维护客户端安装包"
          desc="保存后为草稿。修改已发布资源后需重新发布。"
          width={580}
          footer={
            <>
              <Button
                onClick={() => {
                  ticket.current++;
                  edit(undefined);
                }}
              >
                取消
              </Button>
              <Button loading={busy} variant="primary" onClick={save}>
                {busy ? "计算摘要中" : "保存草稿"}
              </Button>
            </>
          }
        >
          <div className="grid grid-cols-2 gap-4">
            <Field label="客户端名称" required>
              <Input
                maxLength={60}
                value={draft.name}
                onChange={(e) => patch({ name: e.target.value })}
              />
            </Field>
            <Field label="平台">
              <Select value={draft.platform} onChange={(e) => patch({ platform: e.target.value })}>
                {platforms.map((p) => (
                  <option key={p}>{p}</option>
                ))}
              </Select>
            </Field>
            <Field label="版本" required>
              <Input
                placeholder="例如 2.6.12"
                value={draft.version}
                onChange={(e) => patch({ version: e.target.value })}
              />
            </Field>
            <Field label="获取方式">
              <Select
                disabled={busy}
                value={draft.kind}
                onChange={(e) =>
                  patch({
                    kind: e.target.value as Client["kind"],
                    url: "",
                    size: undefined,
                    sha: "",
                  })
                }
              >
                <option value="package">上传包</option>
                <option value="link">HTTPS 外部链接</option>
              </Select>
            </Field>
            <div className="col-span-2 space-y-4">
              {draft.kind === "link" ? (
                <Field label="HTTPS 外部链接" required>
                  <Input
                    type="url"
                    placeholder="https://example.org/client"
                    value={draft.url}
                    onChange={(e) => patch({ url: e.target.value, sha: "" })}
                  />
                </Field>
              ) : (
                <Field
                  label="本地安装包"
                  required
                  hint={
                    draft.size ? <Bytes value={draft.size} /> : "仅在本地计算摘要，最大 128 MiB。"
                  }
                >
                  <input
                    type="file"
                    className="rounded-md border border-line p-2 text-sm"
                    accept=".exe,.msi,.pkg,.dmg,.deb,.rpm,.apk,.zip,.ipa,.appimage"
                    onChange={(e) => digest(e.target.files?.[0])}
                  />
                </Field>
              )}
              <Field
                label="SHA-256"
                required
                hint={
                  draft.kind === "package"
                    ? "由浏览器根据所选文件计算。"
                    : "请输入发布方提供的文件摘要，仅校验格式，不访问外链。"
                }
              >
                <Input
                  className="font-mono"
                  readOnly={draft.kind === "package"}
                  value={draft.sha}
                  onChange={(e) => patch({ sha: e.target.value })}
                />
              </Field>
              <Field label="说明" required>
                <Textarea
                  maxLength={300}
                  placeholder="填写适用范围与更新说明，不包含敏感信息"
                  value={draft.description}
                  onChange={(e) => patch({ description: e.target.value })}
                />
              </Field>
              {error && <Banner tone="bad">{error}</Banner>}
            </div>
          </div>
        </Modal>
      )}
      <ConfirmDialog
        open={!!change}
        onCancel={() => ask(undefined)}
        onConfirm={submit}
        spec={
          change
            ? {
                title: "确认" + change.action,
                target: `${change.next.name} · ${label(change.next)}`,
                danger: removing,
                interruption: removing
                  ? "用户将无法从门户获取此版本，已有 VPN 连接不受影响。"
                  : undefined,
                impact: [
                  `${change.previous?.status || "新增"} → ${change.next.status}`,
                  change.next.kind === "link"
                    ? "外链域名：" + new URL(change.next.url).hostname
                    : "仅处理文件元数据与 SHA-256，不保存文件内容。",
                  change.next.status === "已发布"
                    ? "核验完成后，普通用户可在下载与帮助中获取此项目。"
                    : "此项目不会出现在普通用户门户。",
                  "本次变更将记录在只读审计中。",
                ],
                confirmLabel: "确认提交",
              }
            : null
        }
      />
    </div>
  );
}
