import Papa from "papaparse";
import { useState } from "react";
import { useInventory } from "../Inventory";
import { Button, Select } from "../../ds/primitives";
import { Modal } from "../../ds/overlay";
import { Banner } from "../../ds/feedback";
import { DataTable } from "../../ds/table";
import { ApiClientError } from "../../api/client";
import { previewUserImport, applyUserImport, type ImportPreviewItem } from "../../api/admin";

const fields = ["用户名", "姓名", "角色", "临时天数"];
const sample = `用户名,姓名,角色,临时天数
he.lan,何兰,user,
li.wei,李伟,user,
lin.an,林安,user,7
1bad,错误示例,user,3`;

type Stage = "map" | "preview" | "result";

export default function ImportUsers({ close, reset }: { close: () => void; reset: () => void }) {
  const [stage, next] = useState<Stage>("map");
  const [data, set] = useState<string[][]>([]);
  const [map, assign] = useState<number[]>([]);
  const [err, error] = useState("");
  const [items, nextItems] = useState<ImportPreviewItem[]>([]);
  const [summary, setSummary] = useState("");
  const [busy, start] = useState(false);
  const [result, setResult] = useState<{
    imported: number;
    skipped: number;
    errors: { row: number; error: string }[];
  } | null>(null);
  const { refresh } = useInventory();

  const load = (text: string) => {
    set([]);
    error("");
    if (!text) {
      error("无法读取文件内容，请重新选择。");
      return;
    }
    const p = Papa.parse<string[]>(text, { skipEmptyLines: "greedy", delimiter: "," });
    const h = p.data[0];
    if (
      p.errors.length ||
      !h ||
      p.data.length < 2 ||
      p.data.length > 101 ||
      h.length > 10 ||
      /密码|口令|私钥|密钥|pass|secret|key|token|cookie|BEGIN |ovpn/i.test(text)
    )
      return error("文件含不支持的字段、格式错误或超出 100 行。禁止密码、私钥与配置内容。");
    set(p.data);
    assign(
      fields.map((f, i) =>
        h.findIndex((v) =>
          [f, ["username", "name", "role", "days"][i], ["login", "显示名", "", ""][i]].includes(v),
        ),
      ),
    );
  };

  const rows = data.slice(1).map((row) => {
    const [login, name, r, days] = map.map((j) => row[j]?.trim() || "");
    const role = r || "user";
    return {
      line: data.indexOf(row) + 1,
      login,
      name,
      role,
      days,
    };
  });
  const csvText = () => [data[0], ...data.slice(1)].map((cols) => cols.join(",")).join("\n");

  async function doPreview() {
    start(true);
    error("");
    try {
      const res = await previewUserImport(csvText());
      nextItems(res.items);
      next("preview");
    } catch (e) {
      error(e instanceof ApiClientError ? e.message : String(e));
    } finally {
      start(false);
    }
  }

  async function doSubmit() {
    start(true);
    error("");
    try {
      const res = await applyUserImport(crypto.randomUUID(), csvText());
      setResult(res);
      setSummary(
        `导入完成：成功 ${res.imported} 行，跳过 ${res.skipped} 行。已导入账号为长期临时账号（7 天），首次登录必须修改密码。`,
      );
      await refresh();
      next("result");
      reset();
    } catch (e) {
      error(e instanceof ApiClientError ? e.message : String(e));
    } finally {
      start(false);
    }
  }

  const resultRow = (item: ImportPreviewItem) => {
    const local = rows.find((x) => x.line === item.row);
    const issue = local && (item.valid ? "" : "重复或无效");
    return issue ? (
      <span className="text-bad">跳过 · {issue}</span>
    ) : item.valid ? (
      "通过"
    ) : (
      <span className="text-bad">跳过</span>
    );
  };

  return (
    <Modal
      open
      onClose={close}
      width={750}
      title={`CSV 导入用户 · ${stage === "map" ? "字段映射" : stage === "preview" ? "校验预览" : "导入结果"}`}
      desc="UTF-8，最多 100 行；不导入密码、私钥或其他凭据。导入账号默认 7 天临时期限并强制首次登录改密。"
      footer={
        <>
          <Button onClick={close}>{stage === "result" ? "关闭" : "取消"}</Button>
          {stage === "map" && (
            <Button
              variant="primary"
              disabled={
                !data.length ||
                map[0] < 0 ||
                map[1] < 0 ||
                new Set(map.filter((x) => x >= 0)).size !== map.filter((x) => x >= 0).length
              }
              onClick={() => void doPreview()}
            >
              逐行校验
            </Button>
          )}
          {stage === "preview" && (
            <>
              <Button onClick={() => next("map")} disabled={busy}>
                返回映射
              </Button>
              <Button
                variant="primary"
                disabled={busy || !items.some((x) => x.valid)}
                onClick={() => void doSubmit()}
              >
                {busy ? "导入中…" : `确认导入 ${items.filter((x) => x.valid).length} 行`}
              </Button>
            </>
          )}
        </>
      }
    >
      {stage === "map" ? (
        <div className="space-y-4">
          <input
            type="file"
            accept=".csv"
            className="w-full rounded border border-line p-3"
            onChange={async (e) => {
              const f = e.target.files?.[0];
              if (!f) return;
              if (f.size > 200000) return error("文件过大，最多 200KB。");
              try {
                load(await f.text());
              } catch {
                load("");
              }
            }}
          />
          <Button onClick={() => load(sample)}>加载示例 CSV</Button>
          {err && <Banner tone="bad">{err}</Banner>}
          {!!data.length &&
            fields.map((f, i) => (
              <div key={f} className="grid grid-cols-2">
                {f}
                {i < 2 ? " *" : ""}
                <Select
                  value={map[i]}
                  onChange={(e) => assign(map.map((v, k) => (i === k ? +e.target.value : v)))}
                >
                  <option value={-1}>{["请选择", "请选择", "默认 user", "默认长期"][i]}</option>
                  {data[0].map((v, j) => (
                    <option key={j} value={j}>
                      {v}
                    </option>
                  ))}
                </Select>
              </div>
            ))}
        </div>
      ) : stage === "preview" ? (
        <div className="space-y-4">
          <Banner tone={items.some((x) => !x.valid) ? "warn" : "info"}>
            共 {items.length} 行，有效 {items.filter((x) => x.valid).length} 行，重复/无效{" "}
            {items.filter((x) => !x.valid).length} 行。仅导入有效账号。
          </Banner>
          {err && <Banner tone="bad">{err}</Banner>}
          <DataTable
            rows={items}
            rowKey={(x) => String(x.row)}
            pageSize={8}
            columns={[
              { key: "row", title: "行号" },
              { key: "username", title: "用户名" },
              { key: "display_name", title: "姓名" },
              {
                key: "result",
                title: "结果",
                render: resultRow,
              },
            ]}
          />
        </div>
      ) : (
        <div className="space-y-4">
          <Banner tone={result && result.errors.length ? "warn" : "ok"}>{summary}</Banner>
          {!!result?.errors.length && (
            <DataTable
              rows={result.errors}
              rowKey={(x) => String(x.row)}
              pageSize={8}
              columns={[
                { key: "row", title: "行号" },
                { key: "error", title: "原因" },
              ]}
            />
          )}
        </div>
      )}
    </Modal>
  );
}
