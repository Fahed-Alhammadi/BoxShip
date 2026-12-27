import { Link } from "react-router";
import { displayRef, isOutdated, shortDigest } from "../../api/updates";
import type { UpdateStatus, UpdateTarget } from "../../api/types";
import { formatDate } from "../../format";
import { StatusChip, statusLook } from "./shared";

// Most telling first: an update beats an error beats "not checked" beats "ignored".
const rank: Record<UpdateStatus, number> = {
  available: 0,
  pulled: 0,
  error: 1,
  "not-checkable": 2,
  ignored: 3,
  current: 9,
};

/** The target a row's badge describes. */
function pickTarget(targets: UpdateTarget[] | undefined): UpdateTarget | undefined {
  let best: UpdateTarget | undefined;
  for (const t of targets ?? []) if (!best || rank[t.status] < rank[best.status]) best = t;
  return best && best.status !== "current" ? best : undefined;
}

/** One-line explanation of a target's state (tooltip and accessible name). */
export function describeTarget(t: UpdateTarget): string {
  const ref = displayRef(t.imageRef);
  const checked = formatDate(t.checkedAt);
  switch (t.status) {
    case "available":
      return `A newer image is available for ${ref} (running ${shortDigest(t.localDigest) || "unknown"}, registry ${shortDigest(t.remoteDigest)}). Checked ${checked}.`;
    case "pulled":
      return `A newer image for ${ref} is already on this host (${shortDigest(t.remoteDigest)}); update to use it. Checked ${checked}.`;
    case "error":
      return `The last check of ${ref} failed: ${t.reason || "unknown error"}. Checked ${checked}.`;
    case "not-checkable":
      return `${ref} is not checked: ${t.reason || "no registry digest"}.`;
    case "ignored":
      return `The newer image of ${ref} (${shortDigest(t.remoteDigest)}) is ignored.`;
    default:
      return `${ref} is up to date. Checked ${checked}.`;
  }
}

/**
 * The update status chip next to an image name (containers, stacks, images):
 * accent "Update", amber "Error", grey "Not checked", muted "Ignored"; nothing
 * when current or unknown. targets are every target the row uses. It links
 * to the host's Updates tab.
 */
export function UpdateBadge({ hostId, targets }: { hostId: string; targets: UpdateTarget[] | undefined }) {
  const t = pickTarget(targets);
  if (!t) return null;
  const outdated = (targets ?? []).filter(isOutdated).length;
  const text = describeTarget(t) + (outdated > 1 ? ` ${outdated} images have updates.` : "");
  const filter = isOutdated(t) ? "?show=updates" : t.status === "error" ? "?show=errors" : "";
  return (
    <Link
      to={`/hosts/${encodeURIComponent(hostId)}/updates${filter}`}
      title={text}
      aria-label={`${statusLook[t.status].label}: ${text}`}
      className="-my-0.5 inline-flex py-0.5 align-middle hover:opacity-80"
    >
      <StatusChip status={t.status} />
    </Link>
  );
}
