import type { Host, HostStatus } from "../api/types";
import { Badge, type Tone } from "./ui";

const look: Record<HostStatus, { tone: Tone; label: string }> = {
  online: { tone: "ok", label: "Online" },
  unreachable: { tone: "bad", label: "Unreachable" },
  offline: { tone: "idle", label: "Offline" },
  pending: { tone: "warn", label: "Pending" },
  refused: { tone: "bad", label: "Refused" },
};

/** "Online", "Unreachable", …: the status as a word. */
export function hostStatusLabel(status: HostStatus): string {
  return look[status]?.label ?? status;
}

/** The host's status as a badge: Online, Unreachable, Offline, Pending or Refused. `chip` puts it on a soft fill. */
export function HostStatusBadge({ status, chip = false }: { status: HostStatus; chip?: boolean }) {
  const l = look[status] ?? { tone: "idle" as Tone, label: status };
  return (
    <Badge tone={l.tone} chip={chip}>
      {l.label}
    </Badge>
  );
}

/**
 * "Last seen 5 min ago" for a host that is not online, from what the hosts
 * list reports (agents only); "" when it reports no time, so none is made up.
 */
export function lastSeenText(host: Pick<Host, "status" | "agent"> | undefined, now: number = Date.now()): string {
  if (!host || host.status === "online") return "";
  const seen = timeAgo(host.agent?.lastSeenAt, now);
  return seen ? `Last seen ${seen}` : "";
}

/** "just now", "5 min ago", "3 h ago", "2 days ago". */
export function timeAgo(iso: string | undefined, now: number = Date.now()): string {
  if (!iso) return "";
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "";
  const s = Math.max(0, Math.round((now - t) / 1000));
  if (s < 60) return "just now";
  const m = Math.round(s / 60);
  if (m < 60) return `${m} min ago`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h} h ago`;
  return `${Math.round(h / 24)} days ago`;
}

/** One line explaining a host that is not online (for cards and banners). */
export function hostStatusDetail(host: Host): string {
  switch (host.status) {
    case "online":
      return "";
    case "offline": {
      const seen = timeAgo(host.agent?.lastSeenAt);
      return seen ? `The agent is not connected. Last seen ${seen}.` : "The agent has not connected yet.";
    }
    case "pending":
      return host.error && !host.error.startsWith("waiting")
        ? capitalize(host.error) + "."
        : "Waiting for the agent to connect.";
    case "refused":
      return `The agent was refused: ${host.error || "update the agent"}.`;
    default:
      return host.error || "The host is unreachable.";
  }
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}
