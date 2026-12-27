import {
  useId,
  createContext,
  useContext,
  forwardRef,
  useState,
  type ButtonHTMLAttributes,
  type InputHTMLAttributes,
  type ReactNode,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes,
} from "react";
import { ChevronDown, Eye, EyeOff, LoaderCircle, Search, X } from "lucide-react";
import { cx } from "./cx";

/* ---------- Button ---------- */
type BtnVariant = "primary" | "secondary" | "ghost" | "danger" | "danger-outline" | "link";
type BtnSize = "sm" | "md" | "lg";

const btnVariant: Record<BtnVariant, string> = {
  primary: "bg-brand text-white hover:bg-brand-hover border border-brand hover:border-brand-hover",
  secondary: "bg-surface text-ink border border-line-strong hover:bg-subtle hover:border-ink-3",
  ghost: "bg-transparent text-ink-2 border border-transparent hover:bg-unk-soft hover:text-ink",
  danger: "bg-bad text-white border border-bad hover:bg-bad-hover",
  "danger-outline": "bg-surface text-bad border border-bad-line hover:bg-bad-soft",
  link: "bg-transparent text-brand border border-transparent hover:underline px-0",
};
const btnSize: Record<BtnSize, string> = {
  sm: "h-7 px-2.5 text-xs gap-1",
  md: "h-8 px-3 text-sm gap-1.5",
  lg: "h-10 px-4 text-base gap-2",
};

export type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  variant?: BtnVariant;
  size?: BtnSize;
  icon?: ReactNode;
  loading?: boolean;
};

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  {
    variant = "secondary",
    size = "md",
    icon,
    loading,
    className,
    children,
    disabled,
    type = "button",
    ...rest
  },
  ref,
) {
  return (
    <button
      ref={ref}
      type={type}
      disabled={disabled || loading}
      className={cx(
        "inline-flex items-center justify-center rounded-md font-medium whitespace-nowrap transition-colors select-none",
        "disabled:opacity-50 disabled:pointer-events-none",
        btnVariant[variant],
        btnSize[size],
        className,
      )}
      {...rest}
    >
      {loading ? <LoaderCircle className="size-3.5 animate-spin" aria-hidden /> : icon}
      {children}
    </button>
  );
});

export function IconButton({
  label,
  className,
  children,
  ...rest
}: ButtonHTMLAttributes<HTMLButtonElement> & { label: string }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      className={cx(
        "inline-flex size-8 items-center justify-center rounded-md text-ink-2 hover:bg-unk-soft hover:text-ink transition-colors disabled:opacity-40",
        className,
      )}
      {...rest}
    >
      {children}
    </button>
  );
}

/* ---------- Form controls ---------- */
const FieldContext = createContext<{
  id?: string;
  "aria-invalid"?: boolean;
  "aria-describedby"?: string;
  "aria-required"?: boolean;
}>({});
const controlBase =
  "w-full rounded-md border bg-surface text-sm text-ink placeholder:text-ink-3 transition-colors outline-none focus:border-brand focus:ring-2 focus:ring-brand/15 disabled:bg-subtle disabled:text-ink-3";

export const Input = forwardRef<
  HTMLInputElement,
  InputHTMLAttributes<HTMLInputElement> & { invalid?: boolean }
>(function Input({ className, invalid, ...rest }, ref) {
  return (
    <input
      ref={ref}
      {...useContext(FieldContext)}
      className={cx(
        controlBase,
        "h-8 px-2.5",
        invalid ? "border-bad" : "border-line-strong",
        className,
      )}
      {...(invalid ? { "aria-invalid": true } : {})}
      {...rest}
    />
  );
});

export function PasswordInput(
  props: InputHTMLAttributes<HTMLInputElement> & { invalid?: boolean },
) {
  const [show, setShow] = useState(false);
  const { className, ...rest } = props;
  return (
    <div className="relative">
      <Input {...rest} type={show ? "text" : "password"} className={cx("pr-9", className)} />
      <button
        type="button"
        className="absolute right-1 top-1/2 -translate-y-1/2 inline-flex size-7 items-center justify-center rounded text-ink-3 hover:text-ink"
        onClick={() => setShow((s) => !s)}
        aria-label={show ? "隐藏密码" : "显示密码"}
      >
        {show ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
      </button>
    </div>
  );
}

export function Textarea({
  className,
  invalid,
  ...rest
}: TextareaHTMLAttributes<HTMLTextAreaElement> & { invalid?: boolean }) {
  return (
    <textarea
      {...useContext(FieldContext)}
      {...(invalid ? { "aria-invalid": true } : {})}
      className={cx(
        controlBase,
        "px-2.5 py-2 min-h-20",
        invalid ? "border-bad" : "border-line-strong",
        className,
      )}
      {...rest}
    />
  );
}

export function Select({
  className,
  invalid,
  children,
  ...rest
}: SelectHTMLAttributes<HTMLSelectElement> & { invalid?: boolean }) {
  return (
    <div className={cx("relative", className)}>
      <select
        {...useContext(FieldContext)}
        {...(invalid ? { "aria-invalid": true } : {})}
        className={cx(
          controlBase,
          "h-8 appearance-none pl-2.5 pr-8",
          invalid ? "border-bad" : "border-line-strong",
        )}
        {...rest}
      >
        {children}
      </select>
      <ChevronDown className="pointer-events-none absolute right-2 top-1/2 size-4 -translate-y-1/2 text-ink-3" />
    </div>
  );
}

export function SearchInput({
  value,
  onChange,
  placeholder = "搜索",
  className,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
  className?: string;
}) {
  return (
    <div className={cx("relative", className)}>
      <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-ink-3" />
      <Input
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        className="pl-8 pr-7"
      />
      {value && (
        <button
          type="button"
          onClick={() => onChange("")}
          className="absolute right-1.5 top-1/2 -translate-y-1/2 rounded p-0.5 text-ink-3 hover:text-ink"
          aria-label="清空搜索"
        >
          <X className="size-3.5" />
        </button>
      )}
    </div>
  );
}

export function Field({
  label,
  required,
  hint,
  error,
  children,
  htmlFor,
}: {
  label: ReactNode;
  required?: boolean;
  hint?: ReactNode;
  error?: string | null;
  children: ReactNode;
  htmlFor?: string;
}) {
  const generated = useId(),
    id = htmlFor || generated,
    detail = id + "-detail";
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <label htmlFor={id} className="text-sm font-medium text-ink">
        {label}
        {required && (
          <span className="ml-0.5 text-bad" aria-hidden>
            *
          </span>
        )}
      </label>
      <FieldContext.Provider
        value={{
          id,
          "aria-invalid": error ? true : undefined,
          "aria-required": required,
          "aria-describedby": error || hint ? detail : undefined,
        }}
      >
        {children}
      </FieldContext.Provider>
      {error ? (
        <p id={detail} className="text-xs text-bad" role="alert">
          {error}
        </p>
      ) : hint ? (
        <p id={detail} className="text-xs text-ink-3">
          {hint}
        </p>
      ) : null}
    </div>
  );
}

export function Checkbox({
  checked,
  onChange,
  label,
  indeterminate,
  disabled,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label?: ReactNode;
  indeterminate?: boolean;
  disabled?: boolean;
}) {
  return (
    <label
      className={cx(
        "inline-flex items-center gap-2 text-sm",
        disabled ? "opacity-50" : "cursor-pointer",
      )}
    >
      <input
        type="checkbox"
        className="size-4 rounded border-line-strong accent-brand"
        checked={checked}
        disabled={disabled}
        ref={(el) => {
          if (el) el.indeterminate = !!indeterminate;
        }}
        onChange={(e) => onChange(e.target.checked)}
      />
      {label}
    </label>
  );
}

/* ---------- Layout ---------- */
export function Card({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <section className={cx("rounded-lg border border-line bg-surface shadow-card", className)}>
      {children}
    </section>
  );
}

export function CardHeader({
  title,
  desc,
  extra,
  className,
}: {
  title: ReactNode;
  desc?: ReactNode;
  extra?: ReactNode;
  className?: string;
}) {
  return (
    <header
      className={cx(
        "flex flex-wrap items-start justify-between gap-3 border-b border-line px-4 py-3",
        className,
      )}
    >
      <div className="min-w-0">
        <h2 className="text-[15px] font-semibold text-ink">{title}</h2>
        {desc && <p className="mt-0.5 text-xs text-ink-3">{desc}</p>}
      </div>
      {extra && <div className="flex flex-wrap items-center gap-2">{extra}</div>}
    </header>
  );
}

export function PageHeader({
  title,
  desc,
  actions,
  meta,
}: {
  title: string;
  desc?: ReactNode;
  actions?: ReactNode;
  meta?: ReactNode;
}) {
  return (
    <div className="mb-5 flex flex-wrap items-end justify-between gap-3">
      <div className="min-w-0">
        <h1 className="text-xl font-semibold tracking-tight [overflow-wrap:anywhere] text-ink">
          {title}
        </h1>
        {desc && <p className="mt-1 text-sm text-ink-2">{desc}</p>}
        {meta && <div className="mt-2 flex flex-wrap items-center gap-3">{meta}</div>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

export function DescList({
  items,
  cols = 2,
}: {
  items: { label: string; value: ReactNode }[];
  cols?: 1 | 2 | 3;
}) {
  return (
    <dl
      className={cx(
        "grid gap-x-6 gap-y-3",
        cols === 1 && "grid-cols-1",
        cols === 2 && "grid-cols-1 sm:grid-cols-2",
        cols === 3 && "grid-cols-1 sm:grid-cols-3",
      )}
    >
      {items.map((it) => (
        <div key={it.label} className="min-w-0">
          <dt className="text-xs text-ink-3">{it.label}</dt>
          <dd className="mt-0.5 text-sm text-ink break-words">{it.value}</dd>
        </div>
      ))}
    </dl>
  );
}

export function Mono({ children, className }: { children: ReactNode; className?: string }) {
  return <span className={cx("font-mono text-[12.5px] text-ink", className)}>{children}</span>;
}

/* ---------- Tabs ---------- */
export function Tabs<K extends string>({
  tabs,
  value,
  onChange,
  className,
}: {
  tabs: { key: K; label: string; count?: number }[];
  value: K;
  onChange: (k: K) => void;
  className?: string;
}) {
  return (
    <div
      role="tablist"
      className={cx("flex max-w-full overflow-x-auto gap-1 border-b border-line", className)}
    >
      {tabs.map((t) => {
        const active = t.key === value;
        return (
          <button
            key={t.key}
            role="tab"
            tabIndex={active ? 0 : -1}
            aria-selected={active}
            onKeyDown={(e) => {
              if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
              e.preventDefault();
              const i = tabs.indexOf(t);
              const next =
                e.key === "Home"
                  ? 0
                  : e.key === "End"
                    ? tabs.length - 1
                    : (i + (e.key === "ArrowRight" ? 1 : -1) + tabs.length) % tabs.length;
              e.currentTarget.parentElement?.querySelectorAll("button")[next]?.focus();
              onChange(tabs[next].key);
            }}
            onClick={() => onChange(t.key)}
            className={cx(
              "whitespace-nowrap shrink-0 focus-visible:-outline-offset-2 inline-flex items-center gap-1.5 border-b-2 px-3 py-2 text-sm transition-colors",
              active
                ? "border-brand font-medium text-brand"
                : "border-transparent text-ink-2 hover:text-ink",
            )}
          >
            {t.label}
            {t.count != null && (
              <span
                className={cx(
                  "rounded-full px-1.5 text-[11px] leading-4",
                  active ? "bg-brand-soft text-brand" : "bg-unk-soft text-ink-2",
                )}
              >
                {t.count}
              </span>
            )}
          </button>
        );
      })}
    </div>
  );
}

/* ---------- Segmented ---------- */
export function Segmented<K extends string>({
  options,
  value,
  onChange,
}: {
  options: { key: K; label: string }[];
  value: K;
  onChange: (k: K) => void;
}) {
  return (
    <div className="inline-flex rounded-md border border-line-strong bg-subtle p-0.5">
      {options.map((o) => (
        <button
          key={o.key}
          onClick={() => onChange(o.key)}
          className={cx(
            "h-6 rounded px-2.5 text-xs transition-colors",
            o.key === value
              ? "bg-surface font-medium text-ink shadow-card"
              : "text-ink-2 hover:text-ink",
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

/* ---------- Tooltip (CSS only) ---------- */
export function Tooltip({ content, children }: { content: ReactNode; children: ReactNode }) {
  return (
    <span className="group/tt relative inline-flex">
      {children}
      <span
        role="tooltip"
        className="pointer-events-none invisible absolute bottom-full left-1/2 z-50 mb-1.5 w-max max-w-64 -translate-x-1/2 rounded-md bg-ink px-2 py-1 text-xs leading-snug text-canvas opacity-0 shadow-pop transition-opacity group-hover/tt:visible group-hover/tt:opacity-100 group-focus-within/tt:visible group-focus-within/tt:opacity-100"
      >
        {content}
      </span>
    </span>
  );
}

/* ---------- FormActionBar（全局表单操作栏：左侧状态提示 + 右侧操作按钮） ---------- */
export function FormActionBar({
  changed,
  saving = false,
  saveDisabled = false,
  onSave,
  onReset,
  saveLabel = "保存",
  saveIcon,
  savedHint = "当前为已保存的配置。",
  dirtyHint = "有未保存的更改，保存后立即生效。",
  extra,
}: {
  changed: boolean;
  saving?: boolean;
  saveDisabled?: boolean;
  onSave: () => void;
  onReset?: () => void;
  saveLabel?: string;
  saveIcon?: ReactNode;
  savedHint?: string;
  dirtyHint?: string;
  extra?: ReactNode;
}) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-line bg-surface px-4 py-3">
      <span className="text-xs text-ink-2">{changed ? dirtyHint : savedHint}</span>
      <div className="flex items-center gap-2">
        {extra}
        {onReset && (
          <Button variant="secondary" size="sm" disabled={!changed || saving} onClick={onReset}>
            重置
          </Button>
        )}
        <Button
          variant="primary"
          size="sm"
          icon={saveIcon}
          loading={saving}
          disabled={!changed || saveDisabled}
          onClick={onSave}
        >
          {saveLabel}
        </Button>
      </div>
    </div>
  );
}
