import type { ComponentType, ReactNode } from "react";
import type { LucideProps } from "lucide-react";
import { Squircle } from "./Squircle";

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
    <div className="flex min-h-13 flex-wrap items-center gap-x-3 gap-y-2 px-4 pt-3 pb-1.5 sm:px-5">
      <Squircle icon={icon} size="sm" />
      <H id={id} className="text-base font-semibold">
        {title}
      </H>
      {actions && <div className="ml-auto flex flex-wrap items-center gap-2 max-sm:w-full">{actions}</div>}
    </div>
  );
}
