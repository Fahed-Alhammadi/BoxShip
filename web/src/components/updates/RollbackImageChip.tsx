import { Badge } from "../ui";

const PREFIX = "boxship-rollback:";

/** What a rollback tag keeps the image for ("c.web" → container web). */
function rollbackPurpose(tag: string): string {
  const t = tag.slice(PREFIX.length);
  if (t === "server") return "BoxShip (server)";
  if (t === "agent") return "BoxShip (agent)";
  if (t.startsWith("c.")) return `container ${t.slice(2)}`;
  if (t.startsWith("s.")) {
    const rest = t.slice(2);
    const dot = rest.indexOf(".");
    return dot < 0 ? `stack ${rest}` : `stack ${rest.slice(0, dot)}, service ${rest.slice(dot + 1)}`;
  }
  return t;
}

/** Images list: a "kept for rollback" chip on images tagged boxship-rollback:*. */
export function RollbackImageChip({ repoTags }: { repoTags: string[] }) {
  const tags = (repoTags ?? []).filter((t) => t.startsWith(PREFIX));
  if (tags.length === 0) return null;
  const text = `The previous image of ${tags.map(rollbackPurpose).join("; ")}, kept so the update can be rolled back.`;
  return (
    <span title={text} className="ml-1.5 inline-flex align-middle">
      <Badge tone="idle">Kept for rollback</Badge>
      <span className="sr-only">: {text}</span>
    </span>
  );
}
