import { useId } from "react";
import { useOutdatedOnly } from "../../api/updates";

/**
 * The "Only outdated" toggle of the containers and stacks lists, kept in the
 * URL (?updates=1). It shows when something is outdated (count > 0) or the
 * filter is on, so lists without updates look as before.
 */
export function OutdatedFilter({ count }: { count: number }) {
  const [on, setOn] = useOutdatedOnly();
  const id = useId();
  if (count <= 0 && !on) return null;
  return (
    <label
      htmlFor={id}
      className={`inline-flex h-8 cursor-pointer items-center gap-2 rounded-md border px-2.5 text-[13px] font-medium shadow-xs ${
        on ? "border-accent bg-accent/10 text-accent" : "border-line-strong bg-surface text-fg hover:bg-surface-2"
      }`}
    >
      <input
        id={id}
        type="checkbox"
        className="accent-[var(--accent)]"
        checked={on}
        onChange={(e) => setOn(e.target.checked)}
      />
      Only outdated{count > 0 ? ` (${count})` : ""}
    </label>
  );
}
