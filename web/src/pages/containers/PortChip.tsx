import { Globe } from "lucide-react";
import type { Port } from "../../api/types";
import { formatPort } from "./containerState";
import { portUrl } from "./portLink";

/**
 * One container port. A port published on the host is drawn in the accent
 * colour with a globe (no chip, so a list of ports stays quiet), so it stands out from ports that only other
 * containers can reach. With the host's `address` (and the container
 * running) it is a link that opens the service in a new tab. `short` leaves
 * out "/tcp", which nearly every port is; "/udp" always shows.
 */
export function PortChip({ port, address = "", short = false }: { port: Port; address?: string; short?: boolean }) {
  const text = short ? formatPort(port).replace(/\/tcp$/, "") : formatPort(port);
  if (port.public) {
    const url = portUrl(address, port.public, port.ip, port.type);
    const cls =
      "inline-flex items-center gap-1 font-mono text-code text-accent";
    const inner = (
      <>
        <Globe aria-hidden className="size-3.5 shrink-0" />
        <span className="sr-only">Published: </span>
        {text}
      </>
    );
    if (url) {
      return (
        <a
          href={url}
          target="_blank"
          rel="noopener noreferrer"
          title={`Open ${url}`}
          className={`${cls} hover:underline`}
        >
          {inner}
          <span className="sr-only"> (opens in a new tab)</span>
        </a>
      );
    }
    return (
      <span title={`Published on the host at port ${port.public}`} className={cls}>
        {inner}
      </span>
    );
  }
  return (
    <span
      title="Not published: reachable from Docker networks only"
      className="font-mono text-code text-muted"
    >
      {text}
    </span>
  );
}
