import { useMemo, useState } from "react";
import { Link, useParams } from "react-router";
import { Cable, ExternalLink } from "lucide-react";
import { useContainerList } from "../../api/containers";
import { useHost } from "../../api/hosts";
import { Badge, LineSkeleton, NotRefreshed, PageHeader, panelClass, SearchField, table, TableMessage } from "../../components/ui";
import { LoadFailed, useLoadFailed } from "../../components/LoadFailed";
import { TableFrame } from "../../components/TableFrame";
import { sentenceCase } from "../../format";
import { stateTone } from "../containers/containerState";
import { hostLinkAddress, portUrl } from "../containers/portLink";
import { formatAddress, internalPorts, publishedBindings, scopeOf, type Binding } from "./bindings";

function ContainerCell({ base, c }: { base: string; c: Binding["container"] }) {
  return (
    <span className="flex min-w-0 items-center gap-2">
      <Link to={`${base}/containers/${encodeURIComponent(c.id)}`} title={c.name} className={`min-w-0 truncate ${table.name}`}>
        {c.name}
      </Link>
      {c.state !== "running" && <Badge tone={stateTone(c.state)}>{sentenceCase(c.state)}</Badge>}
    </span>
  );
}

/**
 * Every port of the host's containers: the bindings published on the host
 * (address, host port, container port, protocol), then the ports only other
 * containers can reach. Read from the containers list.
 */
export function PortsPage() {
  const { hostId = "" } = useParams();
  const { host } = useHost(hostId);
  const base = `/hosts/${encodeURIComponent(hostId)}`;
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const [search, setSearch] = useState("");
  const address = hostLinkAddress(host);

  const all = useMemo(() => (Array.isArray(list.data) ? list.data : []), [list.data]);
  const needle = search.trim().toLowerCase();
  const match = (name: string, ...ports: number[]) =>
    !needle || name.toLowerCase().includes(needle) || ports.some((p) => String(p).includes(needle));
  const published = useMemo(() => publishedBindings(all), [all]);
  const internal = useMemo(() => internalPorts(all), [all]);
  const shownPublished = published.filter((b) => match(b.container.name, b.hostPort, b.containerPort));
  const shownInternal = internal.filter((p) => match(p.container.name, p.containerPort));
  const loopback = published.filter((b) => b.loopback).length;
  const failed = useLoadFailed(list);

  return (
    <section className="space-y-4">
      <PageHeader
        title="Ports"
        description={
          list.data
            ? `${published.length} published on this host${loopback ? `, ${loopback} on loopback only` : ""} · ${internal.length} internal only`
            : failed ? undefined : <LineSkeleton />
        }
        actions={<SearchField label="Search ports" placeholder="Container or port" value={search} onChange={setSearch} className="w-full sm:w-64" />}
      />
      {list.data && <NotRefreshed error={list.error} at={list.dataUpdatedAt} />}

      <section aria-labelledby="ports-published" className={panelClass}>
        <div className="flex min-h-11 items-center justify-between gap-3 border-b border-line px-4 py-1.5">
          <h3 id="ports-published" className="text-base font-semibold">
            Published on this host
          </h3>
          {!failed && <span className="figures text-xs text-muted">{shownPublished.length} {shownPublished.length === 1 ? "binding" : "bindings"}</span>}
        </div>
        {failed ? (
          <LoadFailed q={list} what="ports" />
        ) : (
          <TableFrame stackBelow={680}>
            <table className={table.table}>
              <thead className={table.head}>
                <tr>
                  <th className={table.th}>Host address</th>
                  <th className={table.th}>Host port</th>
                  <th className={table.th}>Container port</th>
                  <th className={table.th}>Protocol</th>
                  <th className={table.th}>Container</th>
                  <th className={table.th}>Reachable from</th>
                </tr>
              </thead>
              <tbody>
                {list.isPending && <TableMessage cols={6} loading />}
                {list.isSuccess && shownPublished.length === 0 && (
                  <TableMessage cols={6} icon={<Cable />}>
                    {published.length === 0 ? "No container publishes a port on this host." : "No binding matches the search."}
                  </TableMessage>
                )}
                {shownPublished.map((b) => {
                  const url = b.container.state === "running" ? portUrl(address, b.hostPort, b.addresses[0], b.proto) : null;
                  return (
                    <tr key={`${b.container.id}|${b.hostPort}|${b.containerPort}|${b.proto}`} className={table.row}>
                      <td className={`${table.td} font-mono text-xs in-data-stacked:truncate`} data-line="2" data-grow="">
                        {b.addresses.map(formatAddress).join(", ")}
                      </td>
                      <td className={`${table.td} figures font-mono text-code in-data-stacked:min-w-16`} data-line="1">
                        {url ? (
                          <a
                            href={url}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="inline-flex items-center gap-1 text-accent hover:underline"
                          >
                            {b.hostPort}
                            <ExternalLink aria-hidden="true" className="size-3.5" />
                            <span className="sr-only"> (opens {url} in a new tab)</span>
                          </a>
                        ) : (
                          b.hostPort
                        )}
                      </td>
                      <td className={`${table.td} figures font-mono text-code`} data-line="2">
                        <span className="hidden font-sans text-xs text-muted in-data-stacked:inline">to port </span>
                        {b.containerPort}
                      </td>
                      <td className={`${table.td} font-mono text-code in-data-stacked:mr-2`} data-line="2">
                        {b.proto}
                      </td>
                      <td className={`${table.td} max-w-[24rem] in-data-stacked:max-w-none`} data-line="1" data-grow="">
                        <ContainerCell base={base} c={b.container} />
                      </td>
                      <td className={`${table.td} in-data-stacked:mr-2`} data-line={b.loopback ? "1" : undefined}>
                        {b.loopback ? <Badge tone="warn">Loopback only</Badge> : <span className="text-sm">{scopeOf(b)}</span>}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableFrame>
        )}
      </section>

      {/* Not before the list above has its length: it would be pushed down. */}
      {!list.isPending && !failed && (
        <section aria-labelledby="ports-internal" className={panelClass}>
          <div className="flex min-h-11 flex-wrap items-center justify-between gap-x-3 gap-y-1 border-b border-line px-4 py-1.5">
            <h3 id="ports-internal" className="text-base font-semibold">
              Internal only
            </h3>
            <span className="text-xs text-muted">Exposed but not published: reachable from Docker networks only.</span>
          </div>
          <TableFrame stackBelow={680}>
            <table className={table.table}>
              <thead className={table.head}>
                <tr>
                  <th className={table.th}>Container port</th>
                  <th className={table.th}>Protocol</th>
                  <th className={table.th}>Container</th>
                </tr>
              </thead>
              <tbody>
                {list.isSuccess && shownInternal.length === 0 && (
                  <TableMessage cols={3}>{internal.length === 0 ? "No internal-only ports." : "No port matches the search."}</TableMessage>
                )}
                {shownInternal.map((p) => (
                  <tr key={`${p.container.id}|${p.containerPort}|${p.proto}`} className={table.row}>
                    <td className={`${table.td} figures font-mono text-code in-data-stacked:min-w-16`} data-line="1">
                      {p.containerPort}
                    </td>
                    <td className={`${table.td} font-mono text-code in-data-stacked:order-2 in-data-stacked:mr-2`} data-line="1">
                      {p.proto}
                    </td>
                    <td className={`${table.td} max-w-[24rem] in-data-stacked:max-w-none`} data-line="1" data-grow="">
                      <ContainerCell base={base} c={p.container} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableFrame>
        </section>
      )}
    </section>
  );
}
