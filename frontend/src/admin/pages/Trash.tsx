import { useCallback, useEffect, useState } from "react";
import { RotateCcw, Trash2 } from "lucide-react";
import { Banner, EmptyState } from "../../ds/feedback";
import { Button, Card } from "../../ds/primitives";
import { DataTable } from "../../ds/table";
import { Tag } from "../../ds/status";
import { ConfirmDialog } from "../../ds/overlay";
import { fmtDateTime, requestFailureMessage } from "../../lib/format";
import { listTrash, purgeTrash, restoreTrash } from "../../api/admin";
import type { ApiTrashItem } from "../../api/types";

export function TrashPanel() {
  const [items, setItems] = useState<ApiTrashItem[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [purgeTarget, setPurgeTarget] = useState<ApiTrashItem>();

  const refresh = useCallback(async () => {
    try {
      const result = await listTrash();
      setItems(result.items ?? []);
      setError("");
    } catch (cause) {
      setError(requestFailureMessage(cause, "回收站读取失败"));
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const restore = async (item: ApiTrashItem) => {
    setBusy(true);
    try {
      await restoreTrash(item.type, item.id);
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "恢复失败"));
    } finally {
      setBusy(false);
    }
  };

  const purge = async (item: ApiTrashItem) => {
    setBusy(true);
    try {
      await purgeTrash(item.type, item.id);
      setPurgeTarget(undefined);
      await refresh();
    } catch (cause) {
      setError(requestFailureMessage(cause, "永久删除失败"));
    } finally {
      setBusy(false);
    }
  };

  const displayName = (item: ApiTrashItem) =>
    item.type === "user" ? item.username || item.name : item.name;

  return (
    <>
      {error && (
        <Banner tone="bad" className="mb-4">
          {error}
        </Banner>
      )}
      <Card>
        <DataTable
          rows={items}
          rowKey={(item) => item.type + ":" + item.id}
          state="ready"
          pageSize={10}
          empty={<EmptyState title="回收站为空" desc="删除的用户和证书会显示在这里" />}
          columns={[
            {
              key: "type",
              title: "类型",
              render: (item) => (
                <Tag tone={item.type === "user" ? "brand" : "neutral"} noIcon>
                  {item.type === "user" ? "用户" : "证书"}
                </Tag>
              ),
            },
            {
              key: "name",
              title: "名称",
              sortValue: displayName,
              render: (item) => (
                <span>
                  {displayName(item)}
                  {item.type === "user" && item.name && item.name !== item.username && (
                    <small className="block text-ink-3">{item.name}</small>
                  )}
                  {item.type === "certificate" && item.owner && (
                    <small className="block text-ink-3">用户：{item.owner}</small>
                  )}
                </span>
              ),
            },
            {
              key: "deleted",
              title: "删除时间",
              sortValue: (item) => item.deleted_at,
              render: (item) => fmtDateTime(item.deleted_at),
            },
            {
              key: "certificate",
              title: "证书状态",
              render: (item) =>
                item.type === "user"
                  ? item.certificate_count
                    ? "包含 " +
                      item.certificate_count +
                      " 台证书 · " +
                      (item.certificate_state || "无证书")
                    : "无证书"
                  : item.certificate_state || "无证书",
            },
            {
              key: "actions",
              title: "操作",
              render: (item) => (
                <div className="flex gap-2" onClick={(event) => event.stopPropagation()}>
                  <Button
                    size="sm"
                    icon={<RotateCcw size={13} />}
                    disabled={busy}
                    onClick={() => void restore(item)}
                  >
                    恢复
                  </Button>
                  <Button
                    size="sm"
                    variant="danger-outline"
                    icon={<Trash2 size={13} />}
                    disabled={busy}
                    onClick={() => setPurgeTarget(item)}
                  >
                    永久删除
                  </Button>
                </div>
              ),
            },
          ]}
        />
      </Card>
      <ConfirmDialog
        open={!!purgeTarget}
        spec={
          purgeTarget
            ? {
                title: "永久删除",
                target: displayName(purgeTarget),
                impact: [
                  "清除账号/证书的可恢复资料、登录与 VPN 凭据、申请、策略、连接流量和地址分配。",
                  "保留匿名化墓碑、证书序列号与吊销历史以及审计记录。",
                  "此操作不可恢复。",
                ],
                requireText: displayName(purgeTarget),
                danger: true,
                confirmLabel: "永久删除",
              }
            : null
        }
        onCancel={() => setPurgeTarget(undefined)}
        onConfirm={() => purgeTarget && void purge(purgeTarget)}
        busy={busy}
      />
    </>
  );
}
