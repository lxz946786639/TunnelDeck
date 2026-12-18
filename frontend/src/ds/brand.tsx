import { cx } from './cx'

export const PRODUCT_TITLE = 'TunnelDeck · OpenVPN 管理控制台'

export function LogoMark({ size = 28, className }: { size?: number; className?: string }) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" className={className} aria-hidden>
      <rect width="32" height="32" rx="7" fill="#2458D6" />
      <path d="M7 23V16a9 9 0 0 1 18 0v7" fill="none" stroke="#fff" strokeWidth="2.6" strokeLinecap="round" />
      <path d="M12 23v-6.5a4 4 0 0 1 8 0V23" fill="none" stroke="#fff" strokeOpacity=".55" strokeWidth="2.6" strokeLinecap="round" />
    </svg>
  )
}

export function ProductName({ dark, compact }: { dark?: boolean; compact?: boolean }) {
  return (
    <div className="flex min-w-0 items-center gap-2.5">
      <LogoMark />
      <div className="min-w-0 leading-tight">
        <p className={cx('truncate text-[15px] font-semibold', dark ? 'text-white' : 'text-ink')}>TunnelDeck</p>
        {!compact && <p className={cx('truncate text-[11px]', dark ? 'text-sidebar-ink' : 'text-ink-3')}>OpenVPN 管理控制台</p>}
      </div>
    </div>
  )
}
