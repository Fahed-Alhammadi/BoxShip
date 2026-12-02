import { Globe } from "lucide-react";
import type { Port } from "../../api/types";
import { formatPort } from "./containerState";

/**
 * One container port. A port published on the host is drawn in the accent
 * colour with a globe, so it stands out from ports that only other
 * containers can reach.
 */
export function PortChip({ port }: { port: Port }) {
  const text = formatPort(port);
  if (port.public) {
    return (
      <span
        title={`Published on the host at port ${port.public}`}
        className="inline-flex items-center gap-1 rounded border border-accent/40 bg-accent/10 px-1.5 font-mono text-code text-accent"
      >
        <Globe aria-hidden className="size-3.5 shrink-0" />
        <span className="sr-only">Published: </span>
        {text}
      </span>
    );
  }
  return (
    <span
      title="Not published: reachable from Docker networks only"
      className="rounded border border-line bg-surface-2 px-1.5 font-mono text-code text-muted"
    >
      {text}
    </span>
  );
}
