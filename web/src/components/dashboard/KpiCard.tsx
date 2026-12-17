import type { ComponentType, ReactNode } from "react";
import { Link } from "react-router";
import type { LucideProps } from "lucide-react";
import { ResourceIcon, type Resource } from "../ResourceIcon";

/**
 * One figure of the host overview: symbol and title, the number, one line
 * under it. The whole card opens `to`; links inside `children` sit above it
 * and lead to their own filtered lists.
 */
export function KpiCard({
  title,
  to,
  icon: Icon,
  tint = "neutral",
  value,
  tone = "",
  children,
}: {
  title: string;
  to: string;
  icon: ComponentType<LucideProps>;
  /** The resource family the symbol tile is coloured by. */
  tint?: Resource;
  /** The figure, or null while it is not known. */
  value: number | null;
  /** Colour class of the figure when it needs a look. */
  tone?: string;
  children?: ReactNode;
}) {
  return (
    <section className="relative flex min-w-0 flex-col gap-2 rounded-lg border border-line bg-surface px-5 py-4 transition-colors hover:border-line-strong">
      <h2 className="flex items-center gap-2.5 text-sm font-semibold">
        <ResourceIcon kind={tint} icon={Icon} />
        <Link to={to} className="after:absolute after:inset-0 after:rounded-lg hover:text-accent">
          {title}
        </Link>
      </h2>
      <p className={`figures text-4xl font-extrabold ${tone}`}>{value === null ? "—" : <span>{value}</span>}</p>
      <div className="min-h-5 text-xs text-muted [&_a]:relative [&_a]:z-10 [&_a:hover]:text-fg [&_a:hover]:underline">{children}</div>
    </section>
  );
}

/** A coloured dot before one part of a card's breakdown. */
export function Dot({ className }: { className: string }) {
  return <span aria-hidden="true" className={`inline-block size-1.5 shrink-0 rounded-full ${className}`} />;
}

/**
 * The frame of an overview card: title, an optional quiet "go to" button on
 * the right, then the body. `flush` lets a table run edge to edge.
 */
export function DashCard({
  id,
  title,
  action,
  flush = false,
  className = "",
  children,
}: {
  id: string;
  title: ReactNode;
  action?: ReactNode;
  flush?: boolean;
  className?: string;
  children: ReactNode;
}) {
  return (
    <section aria-labelledby={id} className={`min-w-0 rounded-lg border border-line bg-surface ${className}`}>
      <div className={`flex min-h-16 flex-wrap items-center justify-between gap-2 px-5 py-3 ${flush ? "border-b border-line" : ""}`}>
        <h2 id={id} className="font-wide text-xl font-bold">
          {title}
        </h2>
        {action}
      </div>
      <div className={flush ? "" : "px-5 pb-5"}>{children}</div>
    </section>
  );
}
