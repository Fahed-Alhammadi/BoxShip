import type { ComponentType, ReactNode } from "react";
import type { LucideProps } from "lucide-react";

/** A symbol on a round, softly tinted ground: in front of a panel's title and on the dashboard's tiles. Decorative. */
export function RoundIcon({ icon: Icon, size = "md" }: { icon: ComponentType<LucideProps>; size?: "md" | "lg" }) {
  return (
    <span
      aria-hidden="true"
      className={`inline-flex shrink-0 items-center justify-center rounded-full bg-tint text-accent ${size === "lg" ? "size-12 [&_svg]:size-6" : "size-8 [&_svg]:size-4"}`}
    >
      <Icon strokeWidth={1.75} />
    </span>
  );
}

/**
 * The first row of a list's panel: its symbol and name, and at the right what
 * makes or cleans up things of this kind, the primary button last. The search,
 * the filters and the actions for ticked rows are in the Toolbar under it.
 */
export function ListHead({
  icon,
  title,
  actions,
  id,
  as: H = "h3",
}: {
  icon: ComponentType<LucideProps>;
  title: ReactNode;
  actions?: ReactNode;
  /** For the panel's aria-labelledby. */
  id?: string;
  as?: "h2" | "h3";
}) {
  return (
    <div className="flex min-h-13 flex-wrap items-center gap-x-3 gap-y-2 px-4 pt-2.5 pb-1.5">
      <RoundIcon icon={icon} />
      <H id={id} className="text-base font-semibold">
        {title}
      </H>
      {actions && <div className="ml-auto flex flex-wrap items-center gap-2 max-sm:w-full">{actions}</div>}
    </div>
  );
}
