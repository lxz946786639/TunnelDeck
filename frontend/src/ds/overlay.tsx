import {
  useId,
  useLayoutEffect,
  useRef,
  createContext,
  useCallback,
  useContext,
  useEffect,
  useState,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { CircleCheck, CircleX, Info, TriangleAlert, X } from "lucide-react";
import { cx } from "./cx";
import { Button, Checkbox, Input } from "./primitives";

// Only the foremost layer handles Escape and Tab, including confirmations above drawers.
const layers: HTMLElement[] = [];
export function useLayer<T extends HTMLElement>(open: boolean, onClose: () => void) {
  const ref = useRef<T>(null),
    close = useRef(onClose);
  close.current = onClose;
  useLayoutEffect(() => {
    const root = ref.current;
    if (!open || !root) return;
    const previous = document.activeElement as HTMLElement | null;
    layers.push(root);
    const controls = () =>
      Array.from(
        root.querySelectorAll<HTMLElement>(
          'button:enabled, input:enabled, select:enabled, textarea:enabled,a[href],summary,[tabindex="0"]',
        ),
      ).filter((x) => x.tabIndex >= 0 && x.getClientRects().length);
    if (!root.contains(previous)) (controls()[0] || root).focus({ preventScroll: true });
    function handle(e: KeyboardEvent) {
      if (layers.at(-1) !== root) return;
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopImmediatePropagation();
        close.current();
        return;
      }
      if (e.key !== "Tab") return;
      const all = controls(),
        first = all[0],
        last = all.at(-1);
      if (
        !root!.contains(document.activeElement) ||
        document.activeElement === root ||
        document.activeElement === (e.shiftKey ? first : last)
      ) {
        e.preventDefault();
        (e.shiftKey ? last : first)?.focus();
      }
    }
    document.addEventListener("keydown", handle, true);
    return () => {
      document.removeEventListener("keydown", handle, true);
      const top = layers.at(-1) === root;
      layers.splice(layers.indexOf(root), 1);
      if (top && previous?.isConnected) previous.focus({ preventScroll: true });
    };
  }, [open]);
  return ref;
}

/* ---------- Modal ---------- */
export function Modal({
  open,
  onClose,
  title,
  desc,
  children,
  footer,
  width = 520,
}: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  desc?: ReactNode;
  children?: ReactNode;
  footer?: ReactNode;
  width?: number;
}) {
  const layer = useLayer<HTMLDivElement>(open, onClose),
    titleId = useId();
  if (!open) return null;
  return createPortal(
    <div className="fixed inset-0 z-[60] flex items-center justify-center p-4">
      <div className="absolute inset-0 bg-ink/40" onClick={onClose} />
      <div
        ref={layer}
        tabIndex={-1}
        aria-labelledby={titleId}
        role="dialog"
        aria-modal="true"
        className="relative flex max-h-[92dvh] [overflow-wrap:anywhere] w-full flex-col rounded-lg bg-surface shadow-pop"
        style={{ maxWidth: width }}
      >
        <header className="flex items-start justify-between gap-4 border-b border-line px-5 py-4">
          <div>
            <h2 id={titleId} className="text-base font-semibold text-ink">
              {title}
            </h2>
            {desc && <p className="mt-0.5 text-sm text-ink-2">{desc}</p>}
          </div>
          <button
            onClick={onClose}
            className="-mr-1 rounded p-1 text-ink-3 hover:bg-unk-soft hover:text-ink"
            aria-label="关闭"
          >
            <X className="size-4" />
          </button>
        </header>
        <div className="overflow-y-auto px-5 py-4">{children}</div>
        {footer && (
          <footer className="flex flex-wrap justify-end gap-2 border-t border-line bg-subtle px-5 py-3 rounded-b-lg">
            {footer}
          </footer>
        )}
      </div>
    </div>,
    document.body,
  );
}

/* ---------- Confirm (dangerous) ---------- */
export type ConfirmSpec = {
  title: string;
  target: ReactNode;
  impact: string[];
  interruption?: string;
  confirmLabel: string;
  danger?: boolean;
  /** 要求输入的确认文本，例如目标对象标识 */
  requireText?: string;
  note?: ReactNode;
  /** 自定义确认勾选文案，默认面向「创建后台任务」的确认场景 */
  ackLabel?: string;
};

export function ConfirmDialog({
  open,
  spec,
  onCancel,
  onConfirm,
  busy,
  blocked,
}: {
  open: boolean;
  spec: ConfirmSpec | null;
  onCancel: () => void;
  onConfirm: () => void;
  blocked?: string;
  busy?: boolean;
}) {
  const [ack, setAck] = useState(false);
  const [typed, setTyped] = useState("");
  useEffect(() => {
    if (open) {
      setAck(false);
      setTyped("");
    }
  }, [open]);
  if (!spec) return null;
  const ok = ack && (!spec.requireText || typed.trim() === spec.requireText);
  return (
    <Modal
      open={open}
      onClose={onCancel}
      title={
        <span className="inline-flex items-center gap-2">
          {spec.danger && <TriangleAlert className="size-4 text-bad" />}
          {spec.title}
        </span>
      }
      width={560}
      footer={
        <>
          <Button onClick={onCancel}>取消</Button>
          <Button
            variant={spec.danger ? "danger" : "primary"}
            disabled={!ok || !!blocked}
            loading={busy}
            onClick={onConfirm}
          >
            {spec.confirmLabel}
          </Button>
        </>
      }
    >
      <div className="space-y-4 text-sm">
        <div>
          <p className="mb-1 text-xs font-medium text-ink-3">目标对象</p>
          <div className="rounded-md border border-line bg-subtle px-3 py-2">{spec.target}</div>
        </div>
        <div>
          <p className="mb-1 text-xs font-medium text-ink-3">影响范围</p>
          <ul className="list-disc space-y-1 pl-5 text-ink-2">
            {spec.impact.map((i) => (
              <li key={i}>{i}</li>
            ))}
          </ul>
        </div>
        {spec.interruption && (
          <div className="flex gap-2 rounded-md border border-warn-line bg-warn-soft px-3 py-2 text-ink">
            <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warn" />
            <span>
              <span className="font-medium">可能中断：</span>
              {spec.interruption}
            </span>
          </div>
        )}
        {spec.note && <div className="text-xs text-ink-3">{spec.note}</div>}
        {spec.requireText && (
          <div>
            <p className="mb-1.5 text-xs text-ink-2">
              请输入{" "}
              <span className="rounded bg-unk-soft px-1 font-mono text-ink">
                {spec.requireText}
              </span>{" "}
              以确认
            </p>
            <Input
              aria-label="输入确认文本"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              placeholder={spec.requireText}
              autoComplete="off"
            />
          </div>
        )}
        {blocked && (
          <p className="text-bad" role="alert">
            {blocked}
          </p>
        )}
        <Checkbox
          checked={ack}
          onChange={setAck}
          label={
            spec.ackLabel ??
            "我已了解上述影响，并确认提交。提交后将创建后台任务，受理不代表已生效。"
          }
        />
      </div>
    </Modal>
  );
}

/* ---------- Drawer ---------- */
export function Drawer({
  open,
  onClose,
  title,
  subtitle,
  children,
  footer,
  width = 560,
}: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  subtitle?: ReactNode;
  children?: ReactNode;
  footer?: ReactNode;
  width?: number;
}) {
  const layer = useLayer<HTMLElement>(open, onClose),
    titleId = useId();
  if (!open) return null;
  return createPortal(
    <div className="fixed inset-0 z-50">
      <div className="absolute inset-0 bg-ink/25" onClick={onClose} />
      <aside
        ref={layer}
        tabIndex={-1}
        aria-labelledby={titleId}
        role="dialog"
        aria-modal="true"
        className="absolute right-0 top-0 flex h-dvh [overflow-wrap:anywhere] w-full flex-col bg-surface shadow-drawer"
        style={{ maxWidth: width }}
      >
        <header className="flex items-start justify-between gap-4 border-b border-line px-5 py-4">
          <div className="min-w-0">
            <h2 id={titleId} className="truncate text-base font-semibold text-ink">
              {title}
            </h2>
            {subtitle && <div className="mt-1 text-sm text-ink-2">{subtitle}</div>}
          </div>
          <button
            onClick={onClose}
            className="-mr-1 rounded p-1 text-ink-3 hover:bg-unk-soft hover:text-ink"
            aria-label="关闭"
          >
            <X className="size-4" />
          </button>
        </header>
        <div className="flex-1 overflow-y-auto px-5 py-4">{children}</div>
        {footer && (
          <footer className="flex flex-wrap justify-end gap-2 border-t border-line bg-subtle px-5 py-3">
            {footer}
          </footer>
        )}
      </aside>
    </div>,
    document.body,
  );
}

/* ---------- Toast ---------- */
type ToastTone = "ok" | "info" | "warn" | "bad";
type ToastItem = {
  id: number;
  tone: ToastTone;
  title: string;
  desc?: ReactNode;
  action?: { label: string; onClick: () => void };
};
const ToastCtx = createContext<(t: Omit<ToastItem, "id">) => void>(() => {});
export const useToast = () => useContext(ToastCtx);

const toastIcon: Record<ToastTone, ReactNode> = {
  ok: <CircleCheck className="size-4 text-ok" />,
  info: <Info className="size-4 text-brand" />,
  warn: <TriangleAlert className="size-4 text-warn" />,
  bad: <CircleX className="size-4 text-bad" />,
};

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([]);
  const push = useCallback((t: Omit<ToastItem, "id">) => {
    const id = Date.now() + Math.random();
    setItems((xs) => [...xs, { ...t, id }]);
    setTimeout(() => setItems((xs) => xs.filter((x) => x.id !== id)), 6000);
  }, []);
  return (
    <ToastCtx.Provider value={push}>
      {children}
      <div
        className="pointer-events-none fixed right-4 top-4 z-[80] flex w-[360px] max-w-[calc(100vw-2rem)] flex-col gap-2"
        aria-live="polite"
      >
        {items.map((t) => (
          <div
            key={t.id}
            className="pointer-events-auto flex gap-2.5 rounded-lg border border-line bg-surface p-3 shadow-pop"
          >
            <span className="mt-0.5">{toastIcon[t.tone]}</span>
            <div className="min-w-0 flex-1">
              <p className="text-sm font-medium text-ink">{t.title}</p>
              {t.desc && <div className="mt-0.5 text-xs text-ink-2">{t.desc}</div>}
              {t.action && (
                <button
                  className="mt-1.5 text-xs font-medium text-brand hover:underline"
                  onClick={() => {
                    t.action!.onClick();
                    setItems((xs) => xs.filter((x) => x.id !== t.id));
                  }}
                >
                  {t.action.label}
                </button>
              )}
            </div>
            <button
              className="self-start rounded p-0.5 text-ink-3 hover:text-ink"
              onClick={() => setItems((xs) => xs.filter((x) => x.id !== t.id))}
              aria-label="关闭通知"
            >
              <X className="size-3.5" />
            </button>
          </div>
        ))}
      </div>
    </ToastCtx.Provider>
  );
}

export function Popover({
  open,
  onClose,
  children,
  className,
}: {
  open: boolean;
  onClose: () => void;
  children: ReactNode;
  className?: string;
}) {
  const layer = useLayer<HTMLDivElement>(open, onClose);
  if (!open) return null;
  return (
    <>
      <div className="fixed inset-0 z-40" onClick={onClose} />
      <div
        ref={layer}
        tabIndex={-1}
        className={cx(
          "absolute z-50 mt-1 rounded-lg border border-line bg-surface p-1 shadow-pop",
          className,
        )}
      >
        {children}
      </div>
    </>
  );
}
