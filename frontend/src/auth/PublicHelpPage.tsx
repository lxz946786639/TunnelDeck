import { useEffect } from "react";
import { ArrowLeft, LockKeyhole } from "lucide-react";
import { LogoMark } from "../ds/brand";
import { Link } from "../lib/router";
import HelpContent from "../portal/HelpContent";

/**
 * Pre-login help page: client downloads, install guides and FAQ without
 * requiring a session. Reached from the login page header (`#/help`).
 */
export default function PublicHelpPage() {
  useEffect(() => {
    const previous = document.title;
    document.title = "客户端与帮助 · TunnelDeck";
    return () => {
      document.title = previous;
    };
  }, []);

  return (
    <div className="flex min-h-dvh flex-col bg-[#f5f8fe]">
      <header className="flex min-h-20 items-center justify-between gap-2 px-4 sm:px-10">
        <div className="flex items-center gap-3" aria-label="TunnelDeck">
          <LogoMark size={36} />
          <div className="flex flex-col leading-tight sm:flex-row sm:items-center">
            <strong className="text-[20px] tracking-[-.6px]">TunnelDeck</strong>
            <span className="hidden px-2 text-lg text-slate-400 sm:block">·</span>
            <span className="text-xs font-medium text-slate-600 sm:text-base">OpenVPN 管理控制台</span>
          </div>
        </div>
        <Link
          to="/login"
          className="flex items-center gap-1.5 text-sm font-medium text-slate-600 hover:text-brand"
        >
          <ArrowLeft size={16} />
          返回登录
        </Link>
      </header>
      <main className="mx-auto w-full max-w-3xl flex-1 px-4 py-8 sm:px-6">
        <div className="mb-6">
          <h1 className="text-2xl font-semibold tracking-tight text-ink">客户端与帮助</h1>
          <p className="mt-1 text-sm text-ink-3">无需登录即可下载客户端、查看使用教程与常见问题。</p>
        </div>
        <HelpContent />
      </main>
      <footer className="flex min-h-16 items-center justify-center gap-2 text-xs text-slate-500">
        <LockKeyhole size={14} />
        仅限公司内部授权人员使用
      </footer>
    </div>
  );
}
