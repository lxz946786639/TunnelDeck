import { ShieldCheck, LockKeyhole } from "lucide-react";
import type { ReactNode } from "react";
import { LogoLockup, PRODUCT_TITLE } from "../ds/brand";
import ThemeToggle from "../shared/ThemeToggle";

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
    <div className="relative isolate flex min-h-dvh flex-col bg-canvas">
      <svg
        viewBox="0 0 1440 1000"
        preserveAspectRatio="none"
        aria-hidden
        className="auth-wave pointer-events-none absolute inset-0 -z-10 h-full w-full"
        fill="none"
        stroke="#528af0"
        strokeWidth="1"
        strokeOpacity=".19"
      >
        <Wave />
        <Wave right />
      </svg>
      <header className="flex min-h-20 items-center justify-between gap-2 px-4 sm:px-10">
        <div className="flex min-w-0 items-center gap-3" aria-label={PRODUCT_TITLE}>
          <LogoLockup className="h-9 sm:h-10" />
          <span className="hidden border-l border-line pl-3 text-sm font-medium text-ink-2 sm:block">
            OpenVPN 管理控制台
          </span>
        </div>
        <div className="flex items-center gap-2">
          <ThemeToggle />
          {tools}
        </div>
      </header>
      <main className="flex flex-1 items-center justify-center px-4 py-8">
        <section className="auth-panel w-full max-w-[444px] rounded-2xl border border-line bg-surface px-6 pt-9 pb-7 sm:px-10">
          <div className="mb-7 text-center">
            <div className="mx-auto mb-4 grid size-[68px] place-items-center rounded-full border border-brand-line bg-brand-soft ring-[6px] ring-canvas">
              <ShieldCheck size={37} strokeWidth={1.8} className="fill-brand-soft text-brand" />
            </div>
            <h1 className="text-[25px] font-semibold tracking-tight">{title}</h1>
            <div className="mt-1.5 text-base text-ink-3">{description}</div>
          </div>
          {children}
        </section>
      </main>
      <footer className="flex min-h-20 items-center justify-center gap-2 text-xs text-ink-3">
        <LockKeyhole size={14} />
        仅限公司内部授权人员使用
      </footer>
    </div>
  );
}
