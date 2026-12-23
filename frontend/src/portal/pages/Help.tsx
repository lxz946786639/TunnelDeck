import { useEffect, useState } from "react";
import { ChevronDown, Download, ExternalLink, Package } from "lucide-react";
import { Button, Card, CardHeader, PageHeader, Tabs } from "../../ds/primitives";
import { EmptyState } from "../../ds/feedback";
import { useToast } from "../../ds/overlay";
import { Link } from "../../lib/router";
import { fmtDate, requestFailureMessage } from "../../lib/format";
import Contact from "../Contact";
import { useSystemSettings } from "../../state/systemSettings";
import { clientDownloads, downloadClientPackage } from "../portalApi";
import type { ApiClientPackage } from "../../api/types";

type P = "win" | "mac" | "mobile";
const guides: Record<P, string[]> = {
  win: [
    "从上方“客户端下载”安装 Windows 版 OpenVPN 客户端。",
    "在“我的证书”中，为这台电脑下载本证书配置。",
    "打开客户端，选择“导入配置文件”，选择刚下载的文件。",
    "点击连接；连接成功后回到“概览”确认显示为已连接（状态采集可能有约 1 分钟延迟）。",
  ],
  mac: [
    "通过上方外部链接安装 Tunnelblick。",
    "在“我的证书”中，为这台 Mac 下载本证书配置。",
    "双击配置文件，按提示导入 Tunnelblick。",
    "在菜单栏图标中选择该配置并连接。",
  ],
  mobile: [
    "通过应用商店外部链接安装 OpenVPN Connect。",
    "在手机浏览器登录本门户，于“我的证书”下载本证书配置。",
    "用 OpenVPN Connect 打开该文件并导入。",
    "打开连接开关；如提示添加 VPN 配置，请选择允许。",
  ],
};

const faqsBase = [
  {
    q: "TunnelDeck 登录密码和 VPN 有什么关系？",
    a: "两者相互独立。登录密码只用于登录本门户；VPN 连接使用每台证书独立的客户端证书。修改登录密码不会影响 VPN 连接。",
  },
  {
    q: "证书快到期了怎么办？",
    a: "在“我的证书”中对该证书提交“申请重签”。审批通过并签发完成后，请重新下载配置并导入客户端。",
  },
  {
    q: "换了新电脑，可以把旧配置复制过去吗？",
    a: "不可以。每台证书使用独立证书。请为新证书提交新增申请，并联系管理员吊销不再使用的旧证书。",
  },
  {
    q: "为什么概览显示“连接状态未知”？",
    a: "状态采集暂时不可用时，系统不会用旧数据冒充在线状态。请稍后刷新；如长时间未恢复，请联系管理员。",
  },
  {
    q: "旧 VPN 的证书还能用吗？",
    a: "新平台使用全新的证书体系，旧证书不会导入新平台。请按教程使用新平台签发的证书配置。",
  },
];

export default function Help() {
  const settings = useSystemSettings();
  const [tab, setTab] = useState<P>("win");
  const [clients, setClients] = useState<ApiClientPackage[] | null>(null);
  const [error, setError] = useState("");
  const toast = useToast();
  const faqs = [
    ...faqsBase,
    {
      q: "我最多可以登记几台证书？",
      a: `每人最多 ${settings.certificate_limit_per_user} 台有效证书。已吊销的证书不占用名额；审批中的新增申请会预占名额。`,
    },
  ];

  useEffect(() => {
    let alive = true;
    clientDownloads()
      .then((items) => {
        if (alive) setClients(items);
      })
      .catch((cause) => {
        if (alive) setError(requestFailureMessage(cause, "客户端列表读取失败"));
      });
    return () => {
      alive = false;
    };
  }, []);

  const downloadPackage = async (pkg: ApiClientPackage) => {
    try {
      const blob = await downloadClientPackage(pkg.id)
      const href = URL.createObjectURL(blob)
      const anchor = document.createElement("a")
      anchor.href = href
      anchor.download = `${pkg.name}-${pkg.version}`.replace(/[^A-Za-z0-9._-]+/g, "_")
      document.body.appendChild(anchor)
      anchor.click()
      anchor.remove()
      URL.revokeObjectURL(href)
    } catch (cause) {
      toast({ tone: "bad", title: "客户端下载失败", desc: requestFailureMessage(cause) })
    }
  }

  return (
    <>
      <PageHeader
        title="客户端与帮助"
        desc="管理员发布的客户端安装包与外部链接、使用教程和常见问题。"
      />

      <Card className="mb-4">
        <CardHeader title="客户端下载" desc="仅显示管理员已发布的版本" />
        {error ? (
          <div className="p-4 text-sm text-bad">{error}</div>
        ) : clients === null ? (
          <div className="p-4">
            <EmptyState compact title="加载中…" />
          </div>
        ) : (
          <ul className="divide-y divide-line">
            {!clients.length && (
              <li>
                <EmptyState compact title="暂无已发布客户端" />
              </li>
            )}
            {clients.map((p) => (
              <li key={p.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
                <span className="flex size-9 items-center justify-center rounded-md bg-unk-soft text-ink-2">
                  {p.kind === "package" ? (
                    <Package className="size-4" />
                  ) : (
                    <ExternalLink className="size-4" />
                  )}
                </span>
                <div className="min-w-0 flex-1">
                  <p className="text-sm font-medium">{p.name}</p>
                  <p className="text-xs text-ink-3">
                    {p.platform} · {p.version} · 发布于 {fmtDate(p.published_at)}
                  </p>
                  <p className="mt-1 text-sm text-ink-2 break-words">{p.description}</p>
                  {p.sha256 && (
                    <p className="mt-1 break-all font-mono text-xs text-ink-2">SHA-256 · {p.sha256}</p>
                  )}
                  {p.kind === "link" && p.external_url && (
                    <p className="mt-1 break-all text-xs text-brand">{p.external_url}</p>
                  )}
                </div>
                {p.kind === "package" ? (
                  <Button
                    size="sm"
                    icon={<Download className="size-3.5" />}
                    disabled={!p.storage_ref}
                    onClick={() => void downloadPackage(p)}
                  >
                    下载
                  </Button>
                ) : p.external_url ? (
                  <a href={p.external_url} target="_blank" rel="noreferrer">
                    <Button size="sm" icon={<ExternalLink className="size-3.5" />}>
                      打开链接
                    </Button>
                  </a>
                ) : null}
              </li>
            ))}
          </ul>
        )}
      </Card>

      <Card className="mb-4">
        <CardHeader title="使用教程" />
        <div className="px-4 pt-2">
          <Tabs
            value={tab}
            onChange={setTab}
            tabs={[
              { key: "win", label: "Windows" },
              { key: "mac", label: "macOS" },
              { key: "mobile", label: "iOS / Android" },
            ]}
          />
        </div>
        <ol className="space-y-3 p-4">
          {guides[tab].map((s, i) => (
            <li key={i} className="flex gap-3 text-sm">
              <span className="flex size-6 shrink-0 items-center justify-center rounded-full bg-brand-soft text-xs font-semibold text-brand">
                {i + 1}
              </span>
              <span className="pt-0.5 text-ink-2">{s}</span>
            </li>
          ))}
        </ol>
        <p className="border-t border-line px-4 py-3 text-xs text-ink-3">
          配置文件在{" "}
          <Link to="/portal/certificates" className="text-brand hover:underline">
            我的证书
          </Link>{" "}
          中按证书下载。
        </p>
      </Card>

      <Card>
        <CardHeader title="常见问题" extra={<Contact />} />
        <div className="divide-y divide-line">
          {faqs.map((f) => (
            <details key={f.q} className="group px-4 py-3">
              <summary className="flex cursor-pointer list-none items-center justify-between gap-3 text-sm font-medium text-ink">
                {f.q}
                <ChevronDown className="size-4 shrink-0 text-ink-3 transition-transform group-open:rotate-180" />
              </summary>
              <p className="mt-2 text-sm leading-relaxed text-ink-2">{f.a}</p>
            </details>
          ))}
        </div>
      </Card>
    </>
  );
}
