import { Link } from "react-router";
import { shortGpuUuid, useGpuInfo, useRefreshGpuInfo } from "../api/gpu";
import { RefreshCw } from "lucide-react";
import { useLive } from "../api/live";
import { useHostAway } from "./hostAway";
import { LoadFailed, useLoadFailed } from "./LoadFailed";
import { TableFrame } from "./TableFrame";
import { Badge, Card, ErrorBanner, Facts, IconButton, Loading, NotRefreshed, table } from "./ui";

/** GPU support of a host (available, runtime, devices) with a Refresh button: on Resources and GPUs. */
export function GpuCard({
  hostId,
  title = "GPU",
  devices = true,
  detailsTo,
}: {
  hostId: string;
  title?: string;
  /** false leaves the list of GPUs out (the GPUs page shows them as cards). */
  devices?: boolean;
  /** Where "View GPUs" leads; shown only when the host lists GPUs. */
  detailsTo?: string;
}) {
  const q = useGpuInfo(hostId);
  const refresh = useRefreshGpuInfo(hostId);
  const away = useHostAway() !== "";
  // Without the host the server only answers that it could not ask it.
  const g = away && !q.data?.devices.length ? undefined : q.data;
  const { state } = useLive();
  const failed = useLoadFailed({ data: g, error: q.error });

  return (
    <Card
      as="h3"
      title={
        <span className="flex flex-wrap items-center gap-x-3">
          {title}
          {g && <Badge tone={g.available ? "ok" : "idle"}>{g.available ? "Available" : "Not available"}</Badge>}
        </span>
      }
      actions={
        <>
          {detailsTo && g && g.devices.length > 0 && (
            <Link to={detailsTo} className="mr-1 inline-flex min-h-10 items-center text-sm text-accent hover:underline lg:min-h-0">
              View GPUs
            </Link>
          )}
          <IconButton
            label="Refresh GPU support"
            onClick={() => refresh.mutate()}
            disabled={refresh.isPending || q.isPending || state === "offline" || away}
            className="-mr-2"
          >
            <RefreshCw aria-hidden="true" className={refresh.isPending ? "animate-spin motion-reduce:animate-none" : undefined} />
          </IconButton>
        </>
      }
      flush
    >
      <div className="space-y-3 p-4">
        {failed ? <LoadFailed q={q} what="GPU support" /> : q.isPending && <Loading label="Checking GPU support…" />}
        {g && <NotRefreshed error={q.error} at={q.dataUpdatedAt} />}
        {refresh.error && <ErrorBanner onDismiss={() => refresh.reset()}>{refresh.error.message}</ErrorBanner>}
        {g?.reason && <p className="max-w-prose text-sm text-muted">{g.reason}</p>}
        {g && (
          <Facts
            known
            rows={[
              ["NVIDIA runtime", g.runtime ? (g.defaultRuntime === "nvidia" ? "installed (default)" : "installed") : "not installed"],
              ["CDI devices", g.cdi.length ? <span className="font-mono text-code [overflow-wrap:anywhere]">{g.cdi.join(", ")}</span> : "none"],
              ["Default runtime", g.defaultRuntime && <span className="font-mono text-code">{g.defaultRuntime}</span>],
            ]}
          />
        )}
        {g && devices && g.devices.length === 0 && (
          <p className="max-w-prose text-sm text-muted">
            {g.source === "host"
              ? "No NVIDIA GPUs found on this host."
              : "The host did not list its GPUs. Agents before 0.5, and BoxShip outside Linux, cannot list them; otherwise try Refresh."}
          </p>
        )}
      </div>
      {g && devices && g.devices.length > 0 && (
        <TableFrame stackBelow={560} className="border-t border-line">
          <table className={table.table}>
            <caption className="sr-only">GPUs of this host</caption>
            <thead className={table.head}>
              <tr>
                <th scope="col" className={table.th}>
                  Model
                </th>
                <th scope="col" className={table.th}>
                  Index
                </th>
                <th scope="col" className={table.th}>
                  UUID
                </th>
                <th scope="col" className={table.th}>
                  Bus
                </th>
              </tr>
            </thead>
            <tbody>
              {g.devices.map((d) => (
                <tr key={d.uuid} className={table.row}>
                  <td className={`${table.td} font-medium`} data-line="1" data-grow="">
                    {d.model || "NVIDIA GPU"}
                  </td>
                  <td className={`${table.td} figures`}>{d.index}</td>
                  <td className={`${table.td} font-mono text-xs`} title={d.uuid} data-line="2" data-grow="">
                    {shortGpuUuid(d.uuid)}
                  </td>
                  <td className={`${table.td} font-mono text-xs text-muted in-data-stacked:mr-2`} data-line="2">
                    {d.busId}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableFrame>
      )}
    </Card>
  );
}
