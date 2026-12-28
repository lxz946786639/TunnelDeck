import { useEffect, useState } from "react";
import { Plus, Package, ExternalLink, Upload, Link2, Trash2, Pencil } from "lucide-react";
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
import { Tag, OpStatusTag } from "../../ds/status";
import { DataTable, FilterBar } from "../../ds/table";
import {
  listClientPackages,
  createClientPackageUpload,
  createClientPackageLink,
  publishClientPackage,
  withdrawClientPackage,
  updateClientPackage,
} from "../../api/admin";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import type { ApiClientPackage } from "../../api/types";

const platforms = ["Windows", "macOS", "Linux", "Android", "iOS", "iOS / Android"];
const stateLabels: Record<string, string> = {
  draft: "草稿",
  published: "已发布",
  withdrawn: "已撤回",
};
const badge = (c: ApiClientPackage) => (
  <Tag tone={c.state === "published" ? "ok" : c.state === "draft" ? "brand" : "neutral"}>
    {stateLabels[c.state] ?? c.state}
  </Tag>
);
const label = (c: ApiClientPackage) => c.platform + " · " + c.version;

type DialogState = { mode: "package" } | { mode: "link" } | null;

export default function Clients() {
  const [rows, setRows] = useState<ApiClientPackage[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [q, setQ] = useState("");
  const [platform, setPlatform] = useState("");
  const [state, setState] = useState("");
  const [dialog, setDialog] = useState<DialogState>(null);
  const [detail, view] = useState<ApiClientPackage>();
  const [busy, setBusy] = useState(false);
  const [formError, setFormError] = useState("");
  const [editing, setEditing] = useState(false);
  // edit form
  const [editName, setEditName] = useState("");
  const [editVersion, setEditVersion] = useState("");
  const [editDescription, setEditDescription] = useState("");
  const [editUrl, setEditUrl] = useState("");

  // package form
  const [file, setFile] = useState<File | null>(null);
  const [name, setName] = useState("");
  const [version, setVersion] = useState("");
  const [description, setDescription] = useState("");
  // link form
  const [linkUrl, setLinkUrl] = useState("");
  const [linkName, setLinkName] = useState("");
  const [linkVersion, setLinkVersion] = useState("");
  const [linkDescription, setLinkDescription] = useState("");

  const load = async () => {
    setLoading(true);
    try {
      const result = await listClientPackages();
      setRows(result.items);
      setError("");
    } catch (cause) {
      setError(requestFailureMessage(cause, "客户端包读取失败"));
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const filtered = rows.filter(
    (c) =>
      (!state || state === c.state) &&
      (!platform || platform === c.platform) &&
      (c.name + label(c)).toLowerCase().includes(q.trim().toLowerCase()),
  );

  const resetForm = () => {
    setFile(null);
    setName("");
    setVersion("");
    setDescription("");
    setLinkUrl("");
    setLinkName("");
    setLinkVersion("");
    setLinkDescription("");
    setFormError("");
  };

  const submitPackage = async () => {
    if (!file || !name.trim() || !version.trim())
      return setFormError("请选择安装包并填写名称与版本。");
    setBusy(true);
    setFormError("");
    try {
      await createClientPackageUpload({
        file,
        platform: platform || "Windows",
        name: name.trim(),
        version: version.trim(),
        description: description.trim(),
      });
      setDialog(null);
      resetForm();
      await load();
    } catch (cause) {
      setFormError(requestFailureMessage(cause, "上传失败"));
    } finally {
      setBusy(false);
    }
  };

  const submitLink = async () => {
    if (!linkUrl.trim() || !linkName.trim() || !linkVersion.trim())
      return setFormError("请填写外链地址、名称与版本。");
    if (!/^https:\/\//.test(linkUrl.trim())) return setFormError("外链必须为 HTTPS 地址。");
    setBusy(true);
    setFormError("");
    try {
      await createClientPackageLink({
        platform: platform || "Windows",
        name: linkName.trim(),
        version: linkVersion.trim(),
        external_url: linkUrl.trim(),
        description: linkDescription.trim(),
      });
      setDialog(null);
      resetForm();
      await load();
    } catch (cause) {
      setFormError(requestFailureMessage(cause, "创建失败"));
    } finally {
      setBusy(false);
    }
  };

  const doPublish = async (c: ApiClientPackage) => {
    setBusy(true);
    try {
      await publishClientPackage(c.id);
      view(undefined);
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "发布失败"));
    } finally {
      setBusy(false);
    }
  };
  const openEdit = (c: ApiClientPackage) => {
    setEditName(c.name);
    setEditVersion(c.version);
    setEditDescription(c.description);
    setEditUrl(c.external_url);
    setFormError("");
    setEditing(true);
  };

  const closeEdit = () => {
    setEditing(false);
    setFormError("");
  };

  const submitEdit = async () => {
    if (!editName.trim() || !editVersion.trim()) {
      setFormError("请填写名称与版本。");
      return;
    }
    if (detail?.kind === "link") {
      if (!editUrl.trim()) return setFormError("请填写外链地址。");
      if (!/^https:\/\//.test(editUrl.trim())) return setFormError("外链必须为 HTTPS 地址。");
    }
    setBusy(true);
    setFormError("");
    try {
      await updateClientPackage(detail!.id, {
        name: editName.trim(),
        version: editVersion.trim(),
        description: editDescription.trim(),
        ...(detail!.kind === "link" ? { external_url: editUrl.trim() } : {}),
      });
      closeEdit();
      view(undefined);
      await load();
    } catch (cause) {
      setFormError(requestFailureMessage(cause, "保存失败"));
    } finally {
      setBusy(false);
    }
  };

  const doWithdraw = async (c: ApiClientPackage) => {
    setBusy(true);
    try {
      await withdrawClientPackage(c.id);
      view(undefined);
      await load();
    } catch (cause) {
      setError(requestFailureMessage(cause, "撤回失败"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="space-y-4">
      <Banner tone="neutral">
        门户仅展示已发布的客户端。上传的安装包保存在受限目录，外链仅记录地址与摘要，不执行或分发文件。
      </Banner>
      {error && (
        <Banner tone="bad" title="客户端包操作失败">
          {error}
        </Banner>
      )}
      <Card>
        <FilterBar
          actions={
            <div className="flex gap-2">
              <Button icon={<Upload size={15} />} onClick={() => setDialog({ mode: "package" })}>
                上传安装包
              </Button>
              <Button
                variant="primary"
                icon={<Link2 size={15} />}
                onClick={() => setDialog({ mode: "link" })}
              >
                添加外链
              </Button>
            </div>
          }
        >
          <SearchInput placeholder="搜索名称或版本" value={q} onChange={setQ} />
          <select
            className="h-9 rounded-md border border-line bg-surface px-2 text-sm"
            value={platform}
            onChange={(e) => setPlatform(e.target.value)}
            aria-label="全部平台"
          >
            <option value="">全部平台</option>
            {platforms.map((p) => (
              <option key={p} value={p}>
                {p}
              </option>
            ))}
          </select>
          <select
            className="h-9 rounded-md border border-line bg-surface px-2 text-sm"
            value={state}
            onChange={(e) => setState(e.target.value)}
            aria-label="全部状态"
          >
            <option value="">全部状态</option>
            {Object.entries(stateLabels).map(([key, label]) => (
              <option key={key} value={key}>
                {label}
              </option>
            ))}
          </select>
          <Button
            variant="ghost"
            onClick={() => {
              setQ("");
              setPlatform("");
              setState("");
            }}
          >
            重置
          </Button>
        </FilterBar>
        <DataTable
          rows={filtered}
          state={loading ? "loading" : "ready"}
          onRetry={() => void load()}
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
                  {c.sha256 ? c.sha256.slice(0, 8) + "…" + c.sha256.slice(-6) : "—"}
                </span>
              ),
            },
            { key: "state", title: "状态", render: badge },
            {
              key: "published",
              title: "发布时间",
              sortValue: (c) => c.published_at ?? c.created_at,
              render: (c) => (c.published_at ? fmtDateTime(c.published_at) : "—"),
            },
          ]}
        />
      </Card>

      {detail && (
        <Drawer
          open
          title={editing ? "编辑客户端包" : detail.name}
          subtitle={label(detail)}
          onClose={() => (editing ? closeEdit() : view(undefined))}
          footer={
            editing ? (
              <>
                <Button onClick={closeEdit}>取消</Button>
                <Button variant="primary" loading={busy} onClick={() => void submitEdit()}>
                  保存
                </Button>
              </>
            ) : (
              <>
                <Button icon={<Pencil size={14} />} onClick={() => openEdit(detail)}>
                  编辑
                </Button>
                {detail.state === "draft" && (
                  <Button variant="primary" loading={busy} onClick={() => doPublish(detail)}>
                    发布
                  </Button>
                )}
                {detail.state === "published" && (
                  <Button
                    variant="danger-outline"
                    loading={busy}
                    onClick={() => doWithdraw(detail)}
                  >
                    撤回
                  </Button>
                )}
              </>
            )
          }
        >
          <div className="space-y-5">
            {formError && <Banner tone="bad">{formError}</Banner>}
            {editing && (
              <div className="space-y-4">
                <Field label="名称" required>
                  <Input
                    value={editName}
                    onChange={(e) => setEditName(e.target.value)}
                    maxLength={60}
                  />
                </Field>
                <Field label="版本" required hint="例如 3.9.1.5153">
                  <Input
                    value={editVersion}
                    onChange={(e) => setEditVersion(e.target.value)}
                    maxLength={32}
                  />
                </Field>
                <Field
                  label="说明（可选）"
                  hint="建议写明架构差异，便于用户区分，如 Apple Silicon (arm64) / Intel (x86_64) / x64"
                >
                  <Textarea
                    value={editDescription}
                    onChange={(e) => setEditDescription(e.target.value)}
                    rows={2}
                    maxLength={200}
                  />
                </Field>
                {detail.kind === "link" && (
                  <Field label="HTTPS 外链" required>
                    <Input
                      value={editUrl}
                      onChange={(e) => setEditUrl(e.target.value)}
                      placeholder="https://…"
                    />
                  </Field>
                )}
              </div>
            )}
            {!editing && (
              <DescList
                cols={1}
                items={
                  [
                    { label: "名称", value: detail.name },
                    { label: "平台", value: detail.platform },
                    { label: "版本", value: detail.version },
                    { label: "类型", value: detail.kind === "link" ? "外部链接" : "安装包" },
                    { label: "状态", value: stateLabels[detail.state] ?? detail.state },
                    { label: "SHA-256", value: detail.sha256 || "—" },
                    { label: "说明", value: detail.description || "—" },
                    { label: "创建时间", value: fmtDateTime(detail.created_at, true) },
                    {
                      label: "发布时间",
                      value: detail.published_at ? fmtDateTime(detail.published_at, true) : "—",
                    },
                    detail.kind === "link" && detail.external_url
                      ? {
                          label: "外部链接",
                          value: (
                            <a
                              className="break-all text-brand"
                              href={detail.external_url}
                              target="_blank"
                              rel="noreferrer"
                            >
                              {detail.external_url}
                            </a>
                          ),
                        }
                      : null,
                  ].filter(Boolean) as { label: string; value: React.ReactNode }[]
                }
              />
            )}
          </div>
        </Drawer>
      )}

      <Modal
        open={dialog?.mode === "package"}
        title="上传安装包"
        onClose={() => {
          setDialog(null);
          resetForm();
        }}
        footer={
          <>
            <Button
              onClick={() => {
                setDialog(null);
                resetForm();
              }}
            >
              取消
            </Button>
            <Button variant="primary" loading={busy} onClick={submitPackage}>
              上传并保存为草稿
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          {formError && <Banner tone="bad">{formError}</Banner>}
          <Field label="平台" required>
            <Select value={platform || "Windows"} onChange={(e) => setPlatform(e.target.value)}>
              {platforms.map((p) => (
                <option key={p}>{p}</option>
              ))}
            </Select>
          </Field>
          <Field label="名称" required>
            <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={60} />
          </Field>
          <Field label="版本" required hint="例如 2.6.14">
            <Input value={version} onChange={(e) => setVersion(e.target.value)} maxLength={32} />
          </Field>
          <Field label="安装包" required hint="exe / msi / pkg / dmg / zip 等，≤ 512 MiB">
            <Input type="file" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
          </Field>
          <Field
            label="说明（可选）"
            hint="建议写明架构差异，便于用户区分，如 Apple Silicon (arm64) / Intel (x86_64) / x64"
          >
            <Textarea
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              rows={2}
              maxLength={200}
            />
          </Field>
        </div>
      </Modal>

      <Modal
        open={dialog?.mode === "link"}
        title="添加外部链接"
        onClose={() => {
          setDialog(null);
          resetForm();
        }}
        footer={
          <>
            <Button
              onClick={() => {
                setDialog(null);
                resetForm();
              }}
            >
              取消
            </Button>
            <Button variant="primary" loading={busy} onClick={submitLink}>
              保存为草稿
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          {formError && <Banner tone="bad">{formError}</Banner>}
          <Field label="平台" required>
            <Select value={platform || "Windows"} onChange={(e) => setPlatform(e.target.value)}>
              {platforms.map((p) => (
                <option key={p}>{p}</option>
              ))}
            </Select>
          </Field>
          <Field label="名称" required>
            <Input value={linkName} onChange={(e) => setLinkName(e.target.value)} maxLength={60} />
          </Field>
          <Field label="版本" required>
            <Input
              value={linkVersion}
              onChange={(e) => setLinkVersion(e.target.value)}
              maxLength={32}
            />
          </Field>
          <Field label="HTTPS 外链" required>
            <Input
              value={linkUrl}
              onChange={(e) => setLinkUrl(e.target.value)}
              placeholder="https://…"
            />
          </Field>
          <Field
            label="说明（可选）"
            hint="建议写明架构或适用场景差异，便于用户区分"
          >
            <Textarea
              value={linkDescription}
              onChange={(e) => setLinkDescription(e.target.value)}
              rows={2}
              maxLength={200}
            />
          </Field>
        </div>
      </Modal>
    </div>
  );
}
