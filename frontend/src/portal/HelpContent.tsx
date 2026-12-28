import { useEffect, useState } from "react";
import { ChevronDown, Download, ExternalLink } from "lucide-react";
import { Button, Card, CardHeader, Tabs } from "../ds/primitives";
import { EmptyState } from "../ds/feedback";
import { GooglePlayLogo, PlatformLogo, platformLogoKey } from "../ds/platformLogos";
import { Link } from "../lib/router";
import { fmtDate, requestFailureMessage } from "../lib/format";
import Contact from "./Contact";
import { clientDownloads, clientPackageDownloadUrl } from "./portalApi";
import type { ApiClientPackage } from "../api/types";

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
    q: "忘记 VPN 密码了怎么办？",
    a: "VPN 密码与门户登录密码相互独立，且下载的配置文件中不包含密码。普通证书可在“我的证书”的证书详情页通过“修改 VPN 密码”设置新密码；临时证书的密码由系统自动生成且不可修改。如无法操作，请联系管理员。",
  },
  {
    q: "VPN 密码连续输错会怎样？",
    a: "为防止暴力破解，连续多次输错密码后系统会锁定该 VPN 凭据一段时间（阈值与时长由管理员在全局策略中配置），锁定期满后自动解锁。如需立即解锁，请联系管理员。",
  },
  {
    q: "一次性 VPN 凭据能查看多久？",
    a: "初始/一次性凭据仅在首次查看时显示一次，关闭或刷新页面后无法再次查看，请在查看时立即保存。若未保存，普通证书可在证书详情页设置新密码；临时证书的凭据可在证书详情页再次查看。",
  },
  {
    q: "证书快到期了怎么办？",
    a: "普通证书即将到期时，可在“我的证书”中提交“申请重签”，审批通过并签发完成后请重新下载配置并导入客户端；临时证书不支持重签，到期后无法连接，请及时在“我的证书”中续期。",
  },
  {
    q: "续期证书后需要重新下载配置吗？",
    a: "需要。续期成功后系统会重新签发证书，旧配置文件立即失效，请在“我的证书”中重新下载新配置并导入 VPN 客户端后再连接；续期完成后证书页会自动打开下载弹窗，直接下载即可。VPN 用户名与密码不变，无需重新输入。续期入口仅面向已到期的临时证书，普通证书临近到期请走“申请重签”。",
  },
  {
    q: "临时证书和普通证书有什么区别？",
    a: "普通证书有效期较长，新增与重签申请需管理员审批，到期后可申请重签；临时证书免审批自动签发，有效期较短，适合临时使用，不支持重签，到期后无法连接，仅支持续期。",
  },
  {
    q: "换了新电脑，可以把旧配置复制过去吗？",
    a: "可以。将已下载的配置文件复制到新电脑并导入 VPN 客户端即可继续使用，无需重新申请；也可以在新电脑登录门户，在“我的证书”中重新下载配置。注意配置文件不包含 VPN 密码，连接时仍需输入用户名与密码（密码可在证书详情页修改）。配置文件等同于证书凭据，请妥善保管；设备不再使用时，建议联系管理员吊销旧记录。",
  },
  {
    q: "证书泄漏或遗失了怎么办？",
    a: "请及时在“我的证书”中申请重签，重签批准签发后旧证书会被吊销；无法自行操作时，请联系管理员处理吊销。吊销后旧证书与凭据即刻失效，不能继续连接。",
  },
  {
    q: "一张证书可以在多台设备上使用吗？",
    a: "请一机一用，不要外借给他人。更换新电脑时可迁移配置文件继续使用，但应同时删除旧设备上的配置。配置文件等同于证书凭据，请妥善保管。",
  },
  {
    q: "证书被吊销后怎么办？",
    a: "已吊销的证书无法连接。如需继续使用，请在“我的证书”中提交“申请重签”，经管理员审批并签发后将获得新证书与新凭据，可下载新配置；如不再需要，可直接删除该记录。已吊销的证书不占用证书名额。",
  },
  {
    q: "为什么下载不了配置？",
    a: "只有“有效”或“即将到期”状态的证书才能下载配置。待审批、签发中、签发失败、已吊销或已停用的证书无法下载，请按证书卡片上的状态提示处理（等待签发完成、申请重签或删除记录）。",
  },
  {
    q: "申请批准后多久能签发？",
    a: "管理员批准新增或重签申请后，系统会自动签发证书，通常几分钟内完成。可在“我的申请”中查看实时进度与处理记录；签发成功后凭据就绪，即可在“我的证书”中查看初始凭据并下载配置。",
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

// Platform cards keep a fixed reading order (desktop-first platforms lead);
// unknown platform values each become their own card after the known ones.
const PLATFORM_ORDER = ["windows", "macos", "ios", "android", "linux", "ios / android"];

const PLATFORM_LABELS: Record<string, string> = {
  windows: "Windows",
  macos: "macOS",
  ios: "iOS",
  android: "Android",
  linux: "Linux",
  "ios / android": "iOS / Android",
};

type PlatformGroup = { key: string; label: string; summary: string; items: ApiClientPackage[] };

function groupPackagesByPlatform(items: ApiClientPackage[]): PlatformGroup[] {
  const byKey = new Map<string, ApiClientPackage[]>();
  const labels = new Map<string, string>();
  for (const p of items) {
    const key = platformLogoKey(p.platform) || "unknown";
    const list = byKey.get(key);
    if (list) list.push(p);
    else byKey.set(key, [p]);
    if (!labels.has(key)) labels.set(key, PLATFORM_LABELS[key] || p.platform.trim() || "其他");
  }
  const knownKeys = PLATFORM_ORDER.filter((k) => byKey.has(k));
  const unknownKeys = [...byKey.keys()]
    .filter((k) => !PLATFORM_ORDER.includes(k))
    .sort((a, b) => (labels.get(a) || a).localeCompare(labels.get(b) || b));
  return [...knownKeys, ...unknownKeys].map((key) => {
    const group = byKey.get(key) as ApiClientPackage[];
    // The card subtitle shows the newest published version; store links use
    // their store name (kept in the version field by admins).
    const latest = group.reduce((a, b) => ((b.published_at || "") > (a.published_at || "") ? b : a));
    return {
      key,
      label: labels.get(key) as string,
      summary: latest.kind === "package" ? "v" + latest.version : latest.version,
      items: group,
    };
  });
}

/**
 * Shared help content (client downloads, install guides, FAQ). Used by the
 * authenticated portal help page and the public pre-login help page. The
 * account-specific certificate quota FAQ renders only when certLimit is
 * provided, so anonymous visitors never see policy values.
 */
export default function HelpContent({ certLimit }: { certLimit?: number }) {
  const [tab, setTab] = useState<P>("win");
  const [clients, setClients] = useState<ApiClientPackage[] | null>(null);
  const [error, setError] = useState("");
  const faqs =
    certLimit === undefined
      ? faqsBase
      : [
          ...faqsBase,
          {
            q: "我最多可以登记几台证书？",
            a: `每人最多 ${certLimit} 台有效证书。已吊销的证书不占用名额；审批中的新增申请会预占名额。`,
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

  // Installers are large (100+ MB). Buffering the whole response into a Blob
  // before triggering the click makes the browser silently cancel or stall the
  // download, so navigate directly and let the browser download manager stream
  // it to disk. The endpoint is a public GET: no session or CSRF header needed.
  const downloadPackage = (pkg: ApiClientPackage) => {
    window.location.href = clientPackageDownloadUrl(pkg.id);
  };

  return (
    <>
      <Card className="mb-4">
        <CardHeader title="客户端下载" desc="仅显示管理员已发布的版本" />
        {error ? (
          <div className="p-4 text-sm text-bad">{error}</div>
        ) : clients === null ? (
          <div className="p-4">
            <EmptyState compact title="加载中…" />
          </div>
        ) : !clients.length ? (
          <div className="p-4">
            <EmptyState compact title="暂无已发布客户端" />
          </div>
        ) : (
          <div className="grid gap-4 p-4 sm:grid-cols-2">
            {groupPackagesByPlatform(clients).map((group) => (
              <section
                key={group.key}
                className="overflow-hidden rounded-lg border border-line bg-subtle"
              >
                <header className="flex items-center gap-3 border-b border-line px-4 py-3">
                  <PlatformLogo platform={group.label} className="size-9 shrink-0 text-ink-2" />
                  <div className="min-w-0">
                    <h3 className="truncate text-sm font-semibold">{group.label}</h3>
                    <p className="truncate text-xs text-ink-3">{group.summary}</p>
                  </div>
                </header>
                <ul className="divide-y divide-line">
                  {group.items.map((p) => (
                    <li key={p.id} className="flex items-center gap-3 px-4 py-3">
                      <div className="min-w-0 flex-1">
                        <p className="break-words text-sm">{p.description || p.name}</p>
                        <p className="mt-0.5 text-xs text-ink-3">
                          {p.kind === "package" ? "v" + p.version : p.version} · 发布于{" "}
                          {fmtDate(p.published_at)}
                        </p>
                        {p.sha256 && (
                          <details className="mt-1">
                            <summary className="cursor-pointer text-xs text-ink-3">
                              校验 SHA-256
                            </summary>
                            <p className="mt-1 break-all font-mono text-xs text-ink-2">
                              {p.sha256}
                            </p>
                          </details>
                        )}
                        {p.kind === "link" && p.external_url && (
                          <p className="mt-1 flex items-center gap-1.5 break-all text-xs text-brand">
                            {platformLogoKey(p.platform) === "android" && (
                              <GooglePlayLogo className="size-3.5 shrink-0" />
                            )}
                            {p.external_url}
                          </p>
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
              </section>
            ))}
          </div>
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
