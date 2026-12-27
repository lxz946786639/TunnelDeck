import logoLockup from "../assets/brand/tunneldeck-lockup.png";
import logoLockupDark from "../assets/brand/tunneldeck-lockup-dark.png";
import logoMark from "../assets/brand/tunneldeck-mark.png";
import { cx } from "./cx";

export const PRODUCT_TITLE = "TunnelDeck · OpenVPN 管理控制台";

export function LogoMark({ size = 28, className }: { size?: number; className?: string }) {
  return (
    <img
      src={logoMark}
      width={size}
      height={size}
      className={cx("shrink-0 select-none object-contain", className)}
      alt=""
      aria-hidden
      draggable={false}
    />
  );
}

export function LogoLockup({ className }: { className?: string }) {
  const imgClass = cx("block w-auto max-w-full select-none object-contain", className);
  return (
    <>
      <img
        src={logoLockup}
        width={1400}
        height={306}
        className={cx(imgClass, "logo-light")}
        alt="TunnelDeck"
        draggable={false}
      />
      <img
        src={logoLockupDark}
        width={1400}
        height={306}
        className={cx(imgClass, "logo-dark")}
        alt="TunnelDeck"
        draggable={false}
      />
    </>
  );
}

export function ProductName({ dark, compact }: { dark?: boolean; compact?: boolean }) {
  return (
    <div className="flex min-w-0 items-center gap-2.5">
      {dark ? (
        <span className="grid size-8 shrink-0 place-items-center rounded-lg bg-white shadow-[0_2px_8px_rgba(0,0,0,.18)]">
          <LogoMark size={32} />
        </span>
      ) : (
        <LogoMark />
      )}
      <div className="min-w-0 leading-tight">
        <p className={cx("truncate text-[15px] font-semibold", dark ? "text-white" : "text-ink")}>
          TunnelDeck
        </p>
        {!compact && (
          <p className={cx("truncate text-[11px]", dark ? "text-sidebar-ink" : "text-ink-3")}>
            OpenVPN 管理控制台
          </p>
        )}
      </div>
    </div>
  );
}
