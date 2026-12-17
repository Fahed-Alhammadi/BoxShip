import { Link } from "react-router";
import { useContainerList } from "../../api/containers";
import type { Container } from "../../api/types";
import { isOutdated, useUpdateIndex } from "../../api/updates";
import { sentenceCase } from "../../format";
import { formatAddress, internalPorts, publishedBindings } from "../../pages/ports/bindings";
import { concerns } from "../NeedsAttention";
import { Badge, ButtonLink, table, WrappingRef, type Tone } from "../ui";
import { DashCard } from "./KpiCard";
import { ResourceName } from "../ResourceIcon";

const MAX_SHOWN = 8;

const stateTone: Record<string, Tone> = { running: "ok", paused: "warn", restarting: "warn", dead: "bad" };

/** One container's ports, one per line: "0.0.0.0:8080 → 3000/tcp", "5432/tcp · internal only". */
export function PortLines({ c }: { c: Pick<Container, "id" | "name" | "state" | "ports"> }) {
  const published = publishedBindings([c]);
  const internal = internalPorts([c]);
  if (published.length === 0 && internal.length === 0) return <span className="text-muted">—</span>;
  return (
    <ul className="space-y-0.5">
      {published.map((b) => (
        <li key={`${b.hostPort}/${b.proto}/${b.containerPort}`} className="whitespace-nowrap">
          {formatAddress(b.addresses[0])}:{b.hostPort} <span aria-hidden="true">→</span>
          <span className="sr-only"> to</span> {b.containerPort}/{b.proto}
        </li>
      ))}
      {internal.map((p) => (
        <li key={`${p.containerPort}/${p.proto}`} className="whitespace-nowrap text-muted">
          {p.containerPort}/{p.proto} · internal only
        </li>
      ))}
    </ul>
  );
}

/**
 * Host overview: the host's containers with state, the image they run and
 * their ports. The ones in trouble come first, then those with an update
 * ready, then stopped ones, then the rest by name.
 */
export function InventoryCard({ hostId }: { hostId: string }) {
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const updates = useUpdateIndex(hostId);
  const base = `/hosts/${encodeURIComponent(hostId)}/containers`;

  const all = Array.isArray(list.data) ? list.data : [];
  const trouble = new Map(concerns(all).map((x, i) => [x.id, { ...x, i }]));
  const rows = all
    .map((c) => {
      const t = trouble.get(c.id);
      if (t) return { c, rank: t.i, label: t.what, tone: t.tone };
      if (isOutdated(updates.byContainer.get(c.id))) return { c, rank: 1000, label: `${sentenceCase(c.state)} · update ready`, tone: "warn" as Tone };
      if (c.state !== "running") return { c, rank: 2000, label: sentenceCase(c.state), tone: stateTone[c.state] ?? ("idle" as Tone) };
      return { c, rank: 3000, label: "Running", tone: "ok" as Tone };
    })
    .sort((a, b) => a.rank - b.rank || a.c.name.localeCompare(b.c.name));

  return (
    <DashCard
      id="dash-inventory"
      title="Container inventory"
      flush
      action={
        <ButtonLink to={base} variant="soft" className="h-10 px-3 lg:h-9">
          Containers
        </ButtonLink>
      }
    >
      {list.error ? (
        <p className="px-5 py-6 text-sm text-muted">The container list is not available: {list.error.message}</p>
      ) : list.isPending ? (
        <p className="px-5 py-6 text-sm text-muted">Reading containers…</p>
      ) : rows.length === 0 ? (
        <p className="px-5 py-6 text-sm text-muted">
          No containers on this host yet.{" "}
          <Link to={`/hosts/${encodeURIComponent(hostId)}/templates`} className="text-accent hover:underline">
            Start one from a template
          </Link>
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className={`${table.table} min-w-[40rem]`}>
            <thead className="border-b border-line bg-surface-2/60 text-xs text-muted">
              <tr>
                <th className={table.th}>Container</th>
                <th className={table.th}>State</th>
                <th className={table.th}>Current image</th>
                <th className={table.th}>Ports</th>
              </tr>
            </thead>
            <tbody>
              {rows.slice(0, MAX_SHOWN).map(({ c, label, tone }) => (
                <tr key={c.id} className={table.row}>
                  <td className={table.td}>
                    <ResourceName kind="container" sub="Container">
                      <Link to={`${base}/${encodeURIComponent(c.id)}`} className={table.name}>
                        {c.name}
                      </Link>
                    </ResourceName>
                  </td>
                  <td className={table.td}>
                    <Badge tone={tone} chip>
                      {label}
                    </Badge>
                  </td>
                  <td className={`${table.td} [overflow-wrap:anywhere]`}>
                    <div className="min-w-[12rem] max-w-80"><WrappingRef text={c.image} /></div>
                  </td>
                  <td className={`${table.td} figures`}>
                    <PortLines c={c} />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {rows.length > MAX_SHOWN && (
        <p className="border-t border-line px-5 py-3 text-xs text-muted">
          Showing {MAX_SHOWN} of {rows.length}, the ones that need a look first.{" "}
          <Link to={base} className="text-accent hover:underline">
            All containers
          </Link>
        </p>
      )}
    </DashCard>
  );
}
