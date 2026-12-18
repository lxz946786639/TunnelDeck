import { ChevronRight } from "lucide-react";
import { Link } from "../lib/router";
export type Crumb = { label: string; to?: string };
export default function Breadcrumbs({ items }: { items: Crumb[] }) {
  return (
    <nav aria-label="面包屑" className="flex min-w-0 items-center gap-1 text-sm">
      {items.map((c, i) => (
        <span key={i} className="flex min-w-0 items-center gap-1">
          {i > 0 && <ChevronRight className="size-3.5 shrink-0 text-ink-3" />}
          {c.to && i < items.length - 1 ? (
            <Link to={c.to} className="truncate text-ink-2 hover:text-brand">
              {c.label}
            </Link>
          ) : (
            <span
              className="truncate font-medium"
              aria-current={i === items.length - 1 ? "page" : undefined}
            >
              {c.label}
            </span>
          )}
        </span>
      ))}
    </nav>
  );
}
