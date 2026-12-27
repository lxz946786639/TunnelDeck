import { useMemo, useState, type ReactNode } from "react";
import { ArrowDown, ArrowUp, ArrowUpDown, ChevronLeft, ChevronRight } from "lucide-react";
import { cx } from "./cx";
import { Checkbox, Select } from "./primitives";
import { EmptyState, ErrorState, LoadingBlock, Skeleton } from "./feedback";

export type Column<T> = {
  key: string;
  title: ReactNode;
  render?: (row: T) => ReactNode;
  sortValue?: (row: T) => string | number;
  width?: number | string;
  align?: "left" | "right" | "center";
  className?: string;
};

export type TableState = "ready" | "loading" | "error" | "empty";

export function DataTable<T>({
  columns,
  rows,
  rowKey,
  state = "ready",
  onRowClick,
  selectable,
  selected,
  onSelectedChange,
  pageSize: initialPageSize,
  empty,
  onRetry,
  defaultSort,
  rowClassName,
  mobileCard,
}: {
  columns: Column<T>[];
  rows: T[];
  rowKey: (r: T) => string;
  state?: TableState;
  onRowClick?: (r: T) => void;
  selectable?: boolean;
  selected?: string[];
  onSelectedChange?: (ids: string[]) => void;
  pageSize?: number;
  empty?: ReactNode;
  onRetry?: () => void;
  defaultSort?: { key: string; dir: "asc" | "desc" };
  rowClassName?: (r: T) => string | undefined;
  /** Optional mobile layout: below `lg` rows render as cards via this renderer
   * instead of the table; pagination stays shared. Selection stays on the table. */
  mobileCard?: (row: T) => ReactNode;
}) {
  const [sort, setSort] = useState(defaultSort ?? null);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(initialPageSize ?? 0);

  const sorted = useMemo(() => {
    if (!sort) return rows;
    const col = columns.find((c) => c.key === sort.key);
    if (!col?.sortValue) return rows;
    const sv = col.sortValue;
    return [...rows].sort((a, b) => {
      const va = sv(a);
      const vb = sv(b);
      const r = va < vb ? -1 : va > vb ? 1 : 0;
      return sort.dir === "asc" ? r : -r;
    });
  }, [rows, sort, columns]);

  const total = sorted.length;
  const pages = pageSize ? Math.max(1, Math.ceil(total / pageSize)) : 1;
  const curPage = Math.min(page, pages);
  const view = pageSize ? sorted.slice((curPage - 1) * pageSize, curPage * pageSize) : sorted;

  const viewIds = view.map(rowKey);
  const sel = selected ?? [];
  const allSel = viewIds.length > 0 && viewIds.every((id) => sel.includes(id));
  const someSel = viewIds.some((id) => sel.includes(id));

  const effState: TableState = state === "ready" && rows.length === 0 ? "empty" : state;
  const colSpan = columns.length + (selectable ? 1 : 0);

  return (
    <div>
      {mobileCard && (
        <div className="lg:hidden">
          {effState === "loading" ? (
            <LoadingBlock rows={4} />
          ) : effState === "error" ? (
            <ErrorState compact onRetry={onRetry} />
          ) : effState === "empty" ? (
            (empty ?? <EmptyState compact title="没有符合条件的记录" desc="调整筛选条件后重试" />)
          ) : (
            <ul className="divide-y divide-line">
              {view.map((r) => {
                const id = rowKey(r);
                return (
                  <li
                    key={id}
                    onClick={onRowClick ? () => onRowClick(r) : undefined}
                    className={cx(
                      onRowClick && "cursor-pointer active:bg-subtle",
                      sel.includes(id) && "bg-brand-soft/60",
                      rowClassName?.(r),
                    )}
                  >
                    {mobileCard(r)}
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      )}
      <div className={cx("overflow-x-auto", mobileCard && "hidden lg:block")}>
        <table className="w-full border-collapse text-sm">
          <thead>
            <tr className="border-b border-line bg-subtle">
              {selectable && (
                <th className="w-10 px-3 py-2">
                  <Checkbox
                    checked={allSel}
                    indeterminate={!allSel && someSel}
                    onChange={(v) =>
                      onSelectedChange?.(
                        v
                          ? Array.from(new Set([...sel, ...viewIds]))
                          : sel.filter((id) => !viewIds.includes(id)),
                      )
                    }
                  />
                </th>
              )}
              {columns.map((c) => {
                const active = sort?.key === c.key;
                return (
                  <th
                    key={c.key}
                    style={{ width: c.width }}
                    className={cx(
                      "whitespace-nowrap px-3 py-2 text-left text-xs font-medium text-ink-2",
                      c.align === "right" && "text-right",
                      c.align === "center" && "text-center",
                    )}
                    aria-sort={
                      active ? (sort!.dir === "asc" ? "ascending" : "descending") : undefined
                    }
                  >
                    {c.sortValue ? (
                      <button
                        className={cx(
                          "inline-flex items-center gap-1 hover:text-ink",
                          active && "text-ink",
                        )}
                        onClick={() =>
                          setSort(
                            !active
                              ? { key: c.key, dir: "asc" }
                              : sort!.dir === "asc"
                                ? { key: c.key, dir: "desc" }
                                : null,
                          )
                        }
                      >
                        {c.title}
                        {active ? (
                          sort!.dir === "asc" ? (
                            <ArrowUp className="size-3" />
                          ) : (
                            <ArrowDown className="size-3" />
                          )
                        ) : (
                          <ArrowUpDown className="size-3 opacity-40" />
                        )}
                      </button>
                    ) : (
                      c.title
                    )}
                  </th>
                );
              })}
            </tr>
          </thead>
          <tbody>
            {effState === "loading" &&
              Array.from({ length: 5 }).map((_, i) => (
                <tr key={i} className="border-b border-line last:border-0">
                  {Array.from({ length: colSpan }).map((__, j) => (
                    <td key={j} className="px-3 py-3">
                      <Skeleton className="h-3.5 w-full max-w-32" />
                    </td>
                  ))}
                </tr>
              ))}
            {effState === "error" && (
              <tr>
                <td colSpan={colSpan}>
                  <ErrorState compact onRetry={onRetry} requestId="req-7f3a91c2" />
                </td>
              </tr>
            )}
            {effState === "empty" && (
              <tr>
                <td colSpan={colSpan}>
                  {empty ?? (
                    <EmptyState compact title="没有符合条件的记录" desc="调整筛选条件后重试" />
                  )}
                </td>
              </tr>
            )}
            {effState === "ready" &&
              view.map((r) => {
                const id = rowKey(r);
                const isSel = sel.includes(id);
                return (
                  <tr
                    key={id}
                    tabIndex={onRowClick ? 0 : undefined}
                    onKeyDown={(e) => {
                      if (
                        onRowClick &&
                        e.target === e.currentTarget &&
                        (e.key === "Enter" || e.key === " ")
                      ) {
                        e.preventDefault();
                        onRowClick(r);
                      }
                    }}
                    onClick={onRowClick ? () => onRowClick(r) : undefined}
                    className={cx(
                      "border-b border-line last:border-0 transition-colors",
                      onRowClick &&
                        "cursor-pointer hover:bg-subtle focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-brand",
                      isSel && "bg-brand-soft/60",
                      rowClassName?.(r),
                    )}
                  >
                    {selectable && (
                      <td className="px-3 py-2.5" onClick={(e) => e.stopPropagation()}>
                        <Checkbox
                          checked={isSel}
                          onChange={(v) =>
                            onSelectedChange?.(v ? [...sel, id] : sel.filter((x) => x !== id))
                          }
                        />
                      </td>
                    )}
                    {columns.map((c) => (
                      <td
                        key={c.key}
                        className={cx(
                          "px-3 py-2.5 align-middle text-[13px] text-ink",
                          c.align === "right" && "text-right",
                          c.align === "center" && "text-center",
                          c.className,
                        )}
                      >
                        {c.render
                          ? c.render(r)
                          : String((r as Record<string, unknown>)[c.key] ?? "—")}
                      </td>
                    ))}
                  </tr>
                );
              })}
          </tbody>
        </table>
      </div>
      {pageSize > 0 && effState === "ready" && (
        <Pagination
          page={curPage}
          pages={pages}
          total={total}
          pageSize={pageSize}
          onPage={setPage}
          onPageSize={(s) => {
            setPageSize(s);
            setPage(1);
          }}
        />
      )}
    </div>
  );
}

export function Pagination({
  page,
  pages,
  total,
  pageSize,
  onPage,
  onPageSize,
}: {
  page: number;
  pages: number;
  total: number;
  pageSize: number;
  onPage: (p: number) => void;
  onPageSize?: (s: number) => void;
}) {
  const nums: (number | "…")[] = [];
  for (let i = 1; i <= pages; i++) {
    if (i === 1 || i === pages || Math.abs(i - page) <= 1) nums.push(i);
    else if (nums[nums.length - 1] !== "…") nums.push("…");
  }
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 border-t border-line px-3 py-2.5 text-xs text-ink-2">
      <span>
        共 <span className="font-medium text-ink">{total}</span> 条
      </span>
      <div className="flex flex-wrap items-center gap-1">
        {onPageSize && (
          <Select
            className="mr-2 w-[104px]"
            value={pageSize}
            onChange={(e) => onPageSize(Number(e.target.value))}
            aria-label="每页条数"
          >
            {[5, 10, 20, 50].map((n) => (
              <option key={n} value={n}>
                {n} 条/页
              </option>
            ))}
          </Select>
        )}
        <PageBtn disabled={page <= 1} onClick={() => onPage(page - 1)} label="上一页">
          <ChevronLeft className="size-3.5" />
        </PageBtn>
        {nums.map((n, i) =>
          n === "…" ? (
            <span key={"e" + i} className="px-1 text-ink-3">
              …
            </span>
          ) : (
            <PageBtn key={n} active={n === page} onClick={() => onPage(n)} label={`第 ${n} 页`}>
              {n}
            </PageBtn>
          ),
        )}
        <PageBtn disabled={page >= pages} onClick={() => onPage(page + 1)} label="下一页">
          <ChevronRight className="size-3.5" />
        </PageBtn>
      </div>
    </div>
  );
}

function PageBtn({
  children,
  active,
  disabled,
  onClick,
  label,
}: {
  children: ReactNode;
  active?: boolean;
  disabled?: boolean;
  onClick: () => void;
  label: string;
}) {
  return (
    <button
      aria-label={label}
      aria-current={active ? "page" : undefined}
      disabled={disabled}
      onClick={onClick}
      className={cx(
        "inline-flex h-7 min-w-7 items-center justify-center rounded-md border px-1.5 text-xs tabular-nums transition-colors disabled:opacity-40",
        active
          ? "border-brand bg-brand text-white"
          : "border-line-strong bg-surface text-ink hover:bg-subtle",
      )}
    >
      {children}
    </button>
  );
}

/** 筛选栏容器：左侧条件，右侧操作。 */
export function FilterBar({ children, actions }: { children: ReactNode; actions?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-3 py-2.5">
      <div className="flex flex-wrap items-center gap-2">{children}</div>
      {actions && <div className="flex items-center gap-2">{actions}</div>}
    </div>
  );
}

/** 批量操作栏：选中后出现，结果逐项展示由调用方负责。 */
export function BulkBar({
  count,
  onClear,
  children,
}: {
  count: number;
  onClear: () => void;
  children: ReactNode;
}) {
  if (count === 0) return null;
  return (
    <div className="flex items-center gap-3 border-b border-brand-line bg-brand-soft px-3 py-2 text-sm">
      <span>
        已选择 <span className="font-semibold">{count}</span> 项
      </span>
      <button className="text-xs text-brand hover:underline" onClick={onClear}>
        取消选择
      </button>
      <div className="ml-auto flex items-center gap-2">{children}</div>
    </div>
  );
}
