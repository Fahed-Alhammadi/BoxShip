import { type Port } from "../../api/types";
import { formatPort } from "./containerState";
import { PortChip } from "./PortChip";

/** Ports shown in a row before the rest fold into "+N". */
const PORTS_SHOWN = 2;

/** A container's ports on one line: published ones first, the rest behind "+N" (listed in its tooltip). */
export function PortList({ ports, address }: { ports: Port[]; address: string }) {
  if (ports.length === 0) return <span className="text-muted">—</span>;
  // Docker lists a published port once per address family (0.0.0.0 and ::): show it once.
  const unique = [...new Map(ports.map((p) => [formatPort(p), p])).values()].sort(
    (a, b) => Number(!!b.public) - Number(!!a.public),
  );
  const rest = unique.slice(PORTS_SHOWN);
  return (
    <div className="flex max-w-[14rem] flex-wrap items-center gap-1 3xl:max-w-none">
      {unique.slice(0, PORTS_SHOWN).map((p) => (
        <PortChip key={formatPort(p)} port={p} address={address} short />
      ))}
      {rest.length > 0 && (
        <span className="text-xs text-muted" title={rest.map(formatPort).join("\n")}>
          +{rest.length}
        </span>
      )}
    </div>
  );
}
