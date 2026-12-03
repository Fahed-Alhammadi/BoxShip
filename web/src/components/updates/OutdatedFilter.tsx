import { useOutdatedOnly } from "../../api/updates";
import { FilterToggle } from "../ui";

/**
 * The "Only outdated" toggle of the containers and stacks lists, kept in the
 * URL (?updates=1). It shows when something is outdated (count > 0) or the
 * filter is on, so lists without updates look as before.
 */
export function OutdatedFilter({ count }: { count: number }) {
  const [on, setOn] = useOutdatedOnly();
  if (count <= 0 && !on) return null;
  return (
    <FilterToggle checked={on} onChange={(e) => setOn(e.target.checked)}>
      Only outdated{count > 0 ? ` (${count})` : ""}
    </FilterToggle>
  );
}
