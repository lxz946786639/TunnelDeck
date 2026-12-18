import { ShieldCheck, LockKeyhole } from "lucide-react";
import type { ReactNode } from "react";
import { LogoMark, PRODUCT_TITLE } from "../ds/brand";

function Wave({ right = false }: { right?: boolean }) {
  return (
    <g transform={right ? "translate(1440 50) scale(-1 1)" : undefined}>
      {Array.from({ length: 36 }, (_, i) => (
        <path
          key={i}
          d={`M-20 ${475 + i * 9} C260 ${480 + i * 2} 325 ${925 - i * 8} 825 ${815 - i * 2}`}
        />
      ))}
    </g>
  );
}

export default function AuthFrame({
  children,
  tools,
  title,
  description,
}: {
  children: ReactNode;
  tools: ReactNode;
  title: string;
  description: ReactNode;
}) {
  return (
    <div className="relative isolate flex min-h-dvh flex-col bg-[#f5f8fe]">
      <svg
        viewBox="0 0 1440 1000"
        preserveAspectRatio="none"
        aria-hidden
        className="pointer-events-none absolute inset-0 -z-10 h-full w-full"
        fill="none"
        stroke="#528af0"
        strokeWidth="1"
        strokeOpacity=".19"
      >
        <Wave />
        <Wave right />
      </svg>
      <header className="flex min-h-20 items-center justify-between gap-2 px-4 sm:px-10">
        <div className="flex items-center gap-3" aria-label={PRODUCT_TITLE}>
          <LogoMark size={36} />
          <div className="flex flex-col leading-tight sm:flex-row sm:items-center">
            <strong className="text-[20px] tracking-[-.6px]">TunnelDeck</strong>
            <span className="hidden px-2 text-lg text-slate-400 sm:block">·</span>
            <span className="text-xs font-medium text-slate-600 sm:text-base">
              OpenVPN 管理控制台
            </span>
          </div>
        </div>
        {tools}
      </header>
      <main className="flex flex-1 items-center justify-center px-4 py-8">
        <section className="auth-panel w-full max-w-[444px] rounded-2xl border border-[#e1e8f2] bg-white px-6 pt-9 pb-7 shadow-[0_16px_56px_-12px_rgba(31,69,137,.14),0_2px_6px_rgba(31,69,137,.03)] sm:px-10">
          <div className="mb-7 text-center">
            <div className="mx-auto mb-4 grid size-[68px] place-items-center rounded-full border border-blue-100 bg-blue-50 ring-[6px] ring-[#f7faff]">
              <ShieldCheck size={37} strokeWidth={1.8} className="fill-blue-100 text-brand" />
            </div>
            <h1 className="text-[25px] font-semibold tracking-tight">{title}</h1>
            <div className="mt-1.5 text-base text-slate-500">{description}</div>
          </div>
          {children}
        </section>
      </main>
      <footer className="flex min-h-20 items-center justify-center gap-2 text-xs text-slate-500">
        <LockKeyhole size={14} />
        仅限公司内部授权人员使用
      </footer>
    </div>
  );
}
