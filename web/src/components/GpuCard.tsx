import { useId } from "react";
import { Link } from "react-router";
import { shortGpuUuid, useGpuInfo, useRefreshGpuInfo } from "../api/gpu";
import { RefreshCw } from "lucide-react";
import { Badge, Button, ErrorBanner, table } from "./ui";

/** Host Overview: GPU support (available, runtime, devices) with a Refresh button. */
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
  const g = q.data;
  const titleId = useId();

  return (
    <section aria-labelledby={titleId} aria-busy={q.isPending || refresh.isPending} className="rounded-lg border border-line bg-surface p-5">
      <div className="mb-3 flex items-center justify-between gap-2">
        <h2 id={titleId} className="flex items-center gap-2 text-sm font-semibold">
          {title}
          {g && <Badge tone={g.available ? "ok" : "idle"}>{g.available ? "Available" : "Not available"}</Badge>}
        </h2>
        <div className="flex items-center gap-3">
        {detailsTo && g && g.devices.length > 0 && (
          <Link to={detailsTo} className="text-sm text-accent hover:underline">
            View GPUs
          </Link>
        )}
        <Button
          aria-label="Refresh GPU support"
          onClick={() => refresh.mutate()}
          disabled={refresh.isPending || q.isPending}
        >
          <RefreshCw aria-hidden="true" />
          {refresh.isPending ? "Checking…" : "Refresh"}
        </Button>
        </div>
      </div>

      {q.isPending && <p className="text-sm text-muted">Checking GPU support…</p>}
      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {refresh.error && <ErrorBanner onDismiss={() => refresh.reset()}>{refresh.error.message}</ErrorBanner>}

      {g && (
        <div className="space-y-3">
          {g.reason && <p className="text-sm text-muted">{g.reason}</p>}
          <dl className="grid grid-cols-[minmax(7rem,auto)_1fr] gap-x-6 gap-y-1.5 text-sm">
            <dt className="text-muted">NVIDIA runtime</dt>
            <dd>{g.runtime ? (g.defaultRuntime === "nvidia" ? "installed (default)" : "installed") : "not installed"}</dd>
            <dt className="text-muted">CDI devices</dt>
            <dd className="min-w-0 break-words">{g.cdi.length ? g.cdi.join(", ") : "none"}</dd>
            {g.defaultRuntime && (
              <>
                <dt className="text-muted">Default runtime</dt>
                <dd className="font-mono">{g.defaultRuntime}</dd>
              </>
            )}
          </dl>

          {!devices ? null : g.devices.length > 0 ? (
            <div className="overflow-x-auto rounded-md border border-line">
              <table className={`${table.table} min-w-[24rem]`}>
                <caption className="sr-only">GPUs of this host</caption>
                <thead className={table.head}>
                  <tr>
                    <th scope="col" className={table.th}>#</th>
                    <th scope="col" className={table.th}>Model</th>
                    <th scope="col" className={table.th}>UUID</th>
                    <th scope="col" className={table.th}>Bus</th>
                  </tr>
                </thead>
                <tbody>
                  {g.devices.map((d) => (
                    <tr key={d.uuid} className={table.row}>
                      <td className={`${table.td} tabular-nums`}>{d.index}</td>
                      <td className={table.td}>{d.model || "NVIDIA GPU"}</td>
                      <td className={`${table.td} font-mono text-code`} title={d.uuid}>
                        {shortGpuUuid(d.uuid)}
                      </td>
                      <td className={`${table.td} font-mono text-code`}>{d.busId}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : (
            <p className="text-sm text-muted">
              {g.source === "host"
                ? "No NVIDIA GPUs found on this host."
                : "The host did not list its GPUs. Agents before 0.5, and BoxShip outside Linux, cannot list them; otherwise try Refresh."}
            </p>
          )}
        </div>
      )}
    </section>
  );
}
