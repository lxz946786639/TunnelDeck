import { ArrowRight, Wifi, WifiOff } from "lucide-react";
import { Card, CardHeader, DescList, Mono } from "../../ds/primitives";
import { Bytes, Freshness, OnlineBadge, Tag, accountStatusMeta } from "../../ds/status";
import { Banner, EmptyState, ErrorState, LoadingBlock, Skeleton } from "../../ds/feedback";
import { Link } from "../../lib/router";
import { TZ_LABEL, daysUntil, fmtDateTime, fmtDuration } from "../../lib/format";

import { useSession } from "../../state/session";
import { accountTypeLabel, myProfile } from "../portalApi";

import Contact from "../Contact";

import { usePortal } from "../store";
import { OnboardingEntry } from "../Onboarding";
import AvailabilityCard from "../AvailabilityCard";
import { CertTag, PlatformIcon, certificateUnavailable, expiryText } from "./CertificateAssets";
import type { PortalCertificateAsset } from "../store";

export default function Overview() {
  const { session } = useSession();

  const personal = usePortal();
  const { stale, sample: statusAt, error: loadError } = personal;
  const certificates: PortalCertificateAsset[] = personal.certificates;
  const requests = personal.requests;
  const me = myProfile(session!);
  const conns = personal.sessions;
  const live = conns.find((c) => !c.endedAt);
  const liveDev = live && certificates.find((d) => d.id === live.certificateId);
  const active = certificates.filter((d) => !certificateUnavailable(d));
  const expiringSoon = active.filter((d) => d.notAfter && daysUntil(d.notAfter) <= 30);
  const recent = conns.filter((c) => Date.parse(c.startedAt) >= Date.now() - 7 * 86400000);
  const usable = active.filter((d) => d.config_ready);
  const online = new Set(conns.filter((c) => !c.endedAt).map((c) => c.certificateId)).size;
  const pending = requests.filter((r) => r.status === "pending");
  const reserved = pending.filter((t) => t.kind === "new_certificate").length;
  const monthIn = recent.reduce((s, c) => s + c.bytesIn, 0);
  const monthOut = recent.reduce((s, c) => s + c.bytesOut, 0);
  const am = accountStatusMeta[me.status];
  const loading = personal.stale;
  const error = !!personal.error;

  return (
    <>
      <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold">你好，{me.displayName}</h1>
          <p className="mt-1 text-sm text-ink-2">这里只显示你本人的 VPN 状态、证书与使用记录。</p>
        </div>
        <OnboardingEntry />
      </div>

      {!loading &&
        !error &&
        expiringSoon.map((d) => {
          const temp = d.certificate_type === "temp";
          const req = temp
            ? undefined
            : requests.find(
                (r) => r.certificateId === d.id && r.kind === "reissue" && r.status === "pending",
              );
          const expired =
            d.certStatus === "expired" || (!!d.notAfter && Date.parse(d.notAfter) <= Date.now());
          return (
            <Banner
              key={d.id}
              tone="warn"
              className="mb-4"
              title={`“${d.name}” · ${expiryText(d)}`}
              action={
                <Link
                  to={"/portal/certificates/" + d.id}
                  className="text-sm font-medium text-brand hover:underline"
                >
                  {temp ? (expired ? "去续期" : "查看证书") : req ? "查看进度" : "申请重签"}
                </Link>
              }
            >
              {temp
                ? "临时证书过期后无法连接，请及时关注并续期。"
                : req
                  ? req.status === "approved"
                    ? "重签申请已批准并排队，尚未签发。"
                    : "已提交重签申请，等待管理员审核。"
                  : "证书过期后无法连接，请及时申请重签。"}
            </Banner>
          );
        })}

      <AvailabilityCard />

      {/* Connection status */}
      <Card className="mb-4">
        {loading ? (
          <div className="flex items-center gap-4 p-5">
            <Skeleton className="size-12 rounded-full" />
            <div className="flex-1 space-y-2">
              <Skeleton className="h-5 w-40" />
              <Skeleton className="h-3.5 w-72" />
            </div>
          </div>
        ) : error ? (
          <ErrorState compact title="无法获取连接状态" onRetry={() => void personal.refresh()} />
        ) : (
          <div className="flex flex-col gap-4 p-5 sm:flex-row sm:items-center">
            <span
              className={
                "flex size-12 shrink-0 items-center justify-center rounded-full " +
                (stale
                  ? "bg-unk-soft text-unk"
                  : live
                    ? "bg-ok-soft text-ok"
                    : "bg-unk-soft text-ink-3")
              }
            >
              {live && !stale ? <Wifi className="size-6" /> : <WifiOff className="size-6" />}
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <p className="text-lg font-semibold">
                  {stale ? "连接状态未知" : live ? "已连接" : "当前未连接"}
                </p>
                {stale ? (
                  <Tag tone="unk">未知</Tag>
                ) : live ? (
                  <OnlineBadge />
                ) : (
                  <Tag tone="neutral" noIcon>
                    离线
                  </Tag>
                )}
              </div>
              <p className="mt-1 text-sm text-ink-2">
                {stale
                  ? "状态采集暂不可用，无法确认当前是否在线。"
                  : live && liveDev
                    ? `${liveDev.name} · 已连接 ${fmtDuration(Math.round((Date.parse(statusAt) - new Date(live.startedAt).getTime()) / 1000))} · 本次下行 `
                    : "没有活动的 VPN 连接。"}
                {!stale && live && <Bytes value={live.bytesIn} />}
              </p>
              <div className="mt-1.5">
                <Freshness at={statusAt} forceStale={stale} label="状态采集于" />
              </div>
            </div>
          </div>
        )}
      </Card>

      {!loading && !error && (
        <Card className="mb-4 grid grid-cols-2 gap-y-5 py-5 sm:grid-cols-4">
          {[
            [
              "VPN 可用性",
              !usable.length ? "暂无可用证书" : stale ? "未知" : "可用",
              "/portal/certificates",
            ],
            ["在线证书", stale ? "未知" : online + " 台", "/portal/certificates"],
            ["证书名额（含预占）", `${active.length + reserved} / 3`, "/portal/certificates"],
            ["待处理申请", pending.length + " 项", "/portal/certificates"],
          ].map(([label, value, to]) => (
            <Link
              key={label}
              to={to}
              className="border-line px-4 even:border-l hover:text-brand sm:not-first:border-l"
            >
              <p className="text-xs text-ink-3">{label}</p>
              <p className="mt-1 text-lg font-semibold">{value}</p>
            </Link>
          ))}
        </Card>
      )}
      {!loading && !error && !usable.length && (
        <Banner tone="neutral" className="mb-4">
          请在我的证书中查看证书状态或申请新增证书。
          <Contact />
        </Banner>
      )}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <Card>
          <CardHeader title="我的账号" />
          {loading ? (
            <LoadingBlock rows={3} />
          ) : (
            <div className="space-y-3 p-4">
              <DescList
                cols={1}
                items={[
                  { label: "登录名", value: <Mono>{me.login}</Mono> },
                  { label: "账号类型", value: accountTypeLabel(me.accountType) },
                  {
                    label: "账号状态",
                    value: (
                      <Tag tone={am.tone} icon={am.icon}>
                        {am.label}
                      </Tag>
                    ),
                  },
                ]}
              />
              <p className="text-xs leading-relaxed text-ink-3">
                登录密码只用于本门户；VPN 连接使用证书，两者相互独立。
              </p>
            </div>
          )}
        </Card>

        <Card>
          <CardHeader
            title="证书管理"
            desc={`已登记 ${active.length + reserved} 个证书`}
            extra={
              <Link to="/portal/certificates" className="text-sm text-brand hover:underline">
                管理
              </Link>
            }
          />
          {loading ? (
            <LoadingBlock rows={3} />
          ) : error ? (
            <ErrorState compact onRetry={() => void personal.refresh()} />
          ) : !certificates.length ? (
            <EmptyState compact title="还没有证书" />
          ) : (
            <ul className="divide-y divide-line">
              {certificates.map((d) => (
                <li key={d.id} className="flex items-center gap-3 px-4 py-2.5">
                  <PlatformIcon p={d.platform} className="size-4 shrink-0 text-ink-3" />
                  <div className="min-w-0 flex-1">
                    <Link
                      className="block truncate text-sm text-brand"
                      to={"/portal/certificates/" + d.id}
                    >
                      {d.name}
                    </Link>
                    <p className="truncate text-xs text-ink-3">{expiryText(d)}</p>
                  </div>
                  <CertTag d={d} />
                </li>
              ))}
            </ul>
          )}
        </Card>

        <Card>
          <CardHeader title="近 7 天流量" desc={TZ_LABEL} />
          {loading ? (
            <LoadingBlock rows={3} />
          ) : error ? (
            <ErrorState compact onRetry={() => void personal.refresh()} />
          ) : (
            <div className="grid grid-cols-2 gap-3 p-4">
              <div className="rounded-md bg-subtle p-3">
                <p className="text-xs text-ink-3">下行（接收）</p>
                <p className="mt-1 text-xl font-semibold">{<Bytes value={monthIn} />}</p>
              </div>
              <div className="rounded-md bg-subtle p-3">
                <p className="text-xs text-ink-3">上行（发送）</p>
                <p className="mt-1 text-xl font-semibold">{<Bytes value={monthOut} />}</p>
              </div>
              <p className="col-span-2 text-xs text-ink-3">
                共 {recent.length} 次连接 · 悬停数值查看精确字节数
              </p>
            </div>
          )}
        </Card>
      </div>

      <Card className="mt-4">
        <CardHeader
          title="最近连接"
          extra={
            <Link
              to="/portal/history"
              className="inline-flex items-center gap-1 text-sm text-brand hover:underline"
            >
              全部记录 <ArrowRight className="size-3.5" />
            </Link>
          }
        />
        {loading ? (
          <LoadingBlock rows={3} />
        ) : error ? (
          <ErrorState compact onRetry={() => void personal.refresh()} />
        ) : conns.length === 0 ? (
          <EmptyState compact title="暂无连接记录" desc="首次连接后会显示在这里" />
        ) : (
          <ul className="divide-y divide-line">
            {conns.slice(0, 3).map((c) => {
              const d = certificates.find((x) => x.id === c.certificateId);
              return (
                <li
                  key={c.id}
                  className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2.5 text-sm"
                >
                  <span className="w-28 truncate">{d?.name}</span>
                  <span className="text-ink-2">{fmtDateTime(c.startedAt)}</span>
                  {c.endedAt ? (
                    <span className="text-ink-3">
                      {fmtDuration(
                        Math.round(
                          (new Date(c.endedAt).getTime() - new Date(c.startedAt).getTime()) / 1000,
                        ),
                      )}
                    </span>
                  ) : stale ? (
                    <span className="text-ink-3">状态未知</span>
                  ) : (
                    <OnlineBadge />
                  )}
                  <span className="ml-auto text-ink-2">
                    ↓ <Bytes value={c.bytesIn} /> · ↑ <Bytes value={c.bytesOut} />
                  </span>
                </li>
              );
            })}
          </ul>
        )}
      </Card>
    </>
  );
}
