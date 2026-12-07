import type { ComponentType, ReactNode } from "react";
import { Link } from "react-router";
import type { LucideProps } from "lucide-react";

/**
 * One figure of the dashboard. The whole card opens `to`; links inside
 * `children` sit above it and lead to their own filtered lists.
 */
export function KpiCard({
  title,
  to,
  icon: Icon,
  value,
  tone = "",
  children,
}: {
  title: string;
  to: string;
  icon: ComponentType<LucideProps>;
  /** The figure, or null while it is not known. */
  value: number | null;
  /** Colour class of the figure when it needs a look. */
  tone?: string;
  children?: ReactNode;
}) {
  return (
    <section className="relative flex min-w-0 flex-col gap-2 rounded-lg border border-line bg-surface p-4 transition-colors hover:border-line-strong">
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-sm font-medium text-muted">
          <Link to={to} className="after:absolute after:inset-0 after:rounded-lg hover:text-fg">
            {title}
          </Link>
        </h2>
        <Icon aria-hidden="true" className="size-[18px] shrink-0 text-muted" strokeWidth={1.75} />
      </div>
      <p className={`figures text-3xl font-semibold ${tone}`}>{value === null ? "—" : <span>{value}</span>}</p>
      <div className="min-h-5 text-xs text-muted [&_a]:relative [&_a]:z-10 [&_a:hover]:text-fg [&_a:hover]:underline">{children}</div>
    </section>
  );
}

/** A coloured dot before one part of a card's breakdown. */
export function Dot({ className }: { className: string }) {
  return <span aria-hidden="true" className={`inline-block size-1.5 shrink-0 rounded-full ${className}`} />;
}
