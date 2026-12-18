import Papa from "papaparse";
import { uuid } from "../../lib/uuid";
import { useState } from "react";
import { Button, Select, Checkbox } from "../../ds/primitives";
import { Modal } from "../../ds/overlay";
import { Banner } from "../../ds/feedback";
import { DataTable } from "../../ds/table";
import { OpStatusTag } from "../../ds/status";
import { useOps } from "../../state/ops";
import { useInventory, now, type Account } from "../Inventory";
const fields = ["用户名", "姓名", "角色", "临时天数"];
const sample = `用户名,姓名,角色,临时天数
he.lan,何兰,user,
li.wei,李伟,user,
lin.an,林安,user,7
1bad,错误示例,user,3`;
export default function ImportUsers({ close, reset }: { close: () => void; reset: () => void }) {
  const [data, set] = useState<string[][]>([]),
    [map, assign] = useState<number[]>([]),
    [err, error] = useState(""),
    [preview, next] = useState(false),
    [ack, check] = useState(false),
    [id, start] = useState("");
  const { users, setUsers, run, pending } = useInventory(),
    { ops } = useOps();
  const op = ops.find((o) => o.id === id);
  const load = (text: string) => {
    set([]);
    error("");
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
  const seen = new Set(users.map((u) => u.login.toLowerCase()));
  const rows = data.slice(1).map((row, i) => {
    const [login, name, r, days] = map.map((j) => row[j]?.trim() || ""),
      role = r || "user",
      key = login.toLowerCase();
    const issue =
      row.length !== data[0].length
        ? "列数不符"
        : !/^[a-z][a-z0-9._-]{1,31}$/i.test(login)
          ? "用户名无效"
          : seen.has(key) || pending("name:" + key)
            ? "用户名重复"
            : !name || name.length > 40
              ? "姓名无效"
              : !["user", "admin"].includes(role)
                ? "角色无效"
                : days && !/^[1-9]\d{0,2}$/.test(days)
                  ? "天数无效"
                  : "";
    if (!issue) seen.add(key);
    return { line: i + 2, login, name, role, days, issue };
  });
  const [snapshot, freeze] = useState(rows.slice(0, 0)),
    list = id ? snapshot : rows,
    good = list.filter((x) => !x.issue);
  function submit() {
    freeze(rows);
    reset();
    const batch: Account[] = good.map((x) => ({
      id: uuid(),
      login: x.login,
      displayName: x.name,
      role: x.role as Account["role"],
      status: "first_login",
      accountType: x.days ? "temp" : "long",
      expiresAt: x.days
        ? new Date(Date.now() + Number(x.days) * 86400000).toISOString()
        : undefined,
      createdAt: now(),
    }));
    start(
      run(
        batch.flatMap((a) => [a.id, "name:" + a.login.toLowerCase()]),
        {
          title: "CSV 导入用户",
          category: "账号",
          target: `${batch.length} 个有效账号`,
          steps: ["逐行创建本地账号", "核验并记录审计"],
          items: batch.map((a, i) => `第 ${good[i].line} 行 · ${a.login}`),
          itemsStep: 0,
        },
        (o) =>
          setUsers((xs) => [...batch.filter((_, i) => o.items?.[i].status === "succeeded"), ...xs]),
        false,
      ),
    );
  }
  return (
    <Modal
      open
      onClose={close}
      width={750}
      title={`CSV 导入 · ${id ? "逐行结果" : preview ? "校验预览" : "字段映射"}`}
      desc="仅限演示数据 · UTF-8，最多 100 行；不导入密码、私钥或其他凭据。"
      footer={
        <>
          <Button onClick={close}>{id ? "关闭" : "取消"}</Button>
          {!id &&
            (preview ? (
              <>
                <Button
                  onClick={() => {
                    next(false);
                    check(false);
                  }}
                >
                  返回映射
                </Button>
                <Button variant="primary" disabled={!ack || !good.length} onClick={submit}>
                  确认导入 {good.length} 行
                </Button>
              </>
            ) : (
              <Button
                variant="primary"
                disabled={
                  !data.length ||
                  map[0] < 0 ||
                  map[1] < 0 ||
                  new Set(map.filter((x) => x >= 0)).size !== map.filter((x) => x >= 0).length
                }
                onClick={() => next(true)}
              >
                逐行校验
              </Button>
            ))}
        </>
      }
    >
      {!preview ? (
        <div className="space-y-4">
          <input
            type="file"
            accept=".csv"
            className="w-full rounded border border-line p-3"
            onChange={async (e) => {
              const f = e.target.files?.[0];
              if (f)
                try {
                  load(f.size > 200000 ? "" : await f.text());
                } catch {
                  load("");
                }
            }}
          />
          <Button onClick={() => load(sample)}>加载演示 CSV</Button>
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
      ) : (
        <div className="space-y-4">
          <Banner tone={good.length < list.length ? "warn" : "info"}>
            有效 {good.length} 行，跳过 {list.length - good.length}{" "}
            行。仅导入有效账号，首次登录需改密。{op && <OpStatusTag status={op.status} />}
          </Banner>
          <DataTable
            rows={list}
            rowKey={(x) => String(x.line)}
            pageSize={5}
            columns={[
              { key: "line", title: "行号" },
              { key: "login", title: "用户名" },
              { key: "name", title: "姓名" },
              { key: "role", title: "角色" },
              { key: "days", title: "有效期", render: (x) => (x.days ? x.days + " 天" : "长期") },
              {
                key: "result",
                title: "结果",
                render: (x) =>
                  x.issue ? (
                    <span className="text-bad">跳过 · {x.issue}</span>
                  ) : !op ? (
                    "通过"
                  ) : op.status === "succeeded" ? (
                    "已导入"
                  ) : (
                    {
                      pending: "排队中",
                      running: "处理中",
                      succeeded: "待核验",
                      failed: "失败",
                      skipped: "跳过",
                    }[op.items![good.indexOf(x)].status]
                  ),
              },
            ]}
          />
          {!id && (
            <Checkbox
              checked={ack}
              onChange={check}
              label="已确认账号及管理员权限。临时账号到期将撤销会话、限制下载、断开 VPN 并吊销证书。"
            />
          )}
        </div>
      )}
    </Modal>
  );
}
