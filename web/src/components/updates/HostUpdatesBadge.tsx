import type { UpdatesHostSummary } from "../../api/types";
import { AccentPill } from "./shared";

/** Home page host card: "N updates" (accent), nothing when there are none. */
export function HostUpdatesBadge({ summary }: { summary: UpdatesHostSummary | undefined }) {
  const n = summary?.available ?? 0;
  if (n <= 0) return null;
  return <AccentPill>{n === 1 ? "1 update" : `${n} updates`}</AccentPill>;
}
