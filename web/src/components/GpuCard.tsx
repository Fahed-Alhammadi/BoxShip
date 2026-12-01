import { useId } from "react";
import { shortGpuUuid, useGpuInfo, useRefreshGpuInfo } from "../api/gpu";
import { Badge, Button, ErrorBanner } from "./ui";

/** Host Overview: GPU support (available, runtime, devices) with a Refresh button. */
export function GpuCard({ hostId }: { hostId: string }) {
  const q = useGpuInfo(hostId);
  const refresh = useRefreshGpuInfo(hostId);
  const g = q.data;
  const titleId = useId();

  return (
    <section aria-labelledby={titleId} aria-busy={q.isPending || refresh.isPending} className="rounded-lg border border-line bg-surface p-4">
      <div className="mb-3 flex items-center justify-between gap-2">
        <h2 id={titleId} className="flex items-center gap-2 text-sm font-semibold">
          GPU
          {g && <Badge tone={g.available ? "ok" : "idle"}>{g.available ? "Available" : "Not available"}</Badge>}
        </h2>
        <Button
          aria-label="Refresh GPU support"
          onClick={() => refresh.mutate()}
          disabled={refresh.isPending || q.isPending}
        >
          {refresh.isPending ? "Checking…" : "Refresh"}
        </Button>
      </div>

      {q.isPending && <p className="text-sm text-muted">Checking GPU support…</p>}
      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {refresh.error && <ErrorBanner onDismiss={() => refresh.reset()}>{refresh.error.message}</ErrorBanner>}

      {g && (
        <div className="space-y-3">
          {g.reason && <p className="text-sm text-muted">{g.reason}</p>}
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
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

          {g.devices.length > 0 ? (
            <div className="overflow-x-auto">
              <table className="w-full min-w-[24rem] text-left text-sm">
                <caption className="sr-only">GPUs of this host</caption>
                <thead className="text-xs text-muted uppercase">
                  <tr>
                    <th scope="col" className="py-1 pr-3 font-medium">#</th>
                    <th scope="col" className="py-1 pr-3 font-medium">Model</th>
                    <th scope="col" className="py-1 pr-3 font-medium">UUID</th>
                    <th scope="col" className="py-1 font-medium">Bus</th>
                  </tr>
                </thead>
                <tbody>
                  {g.devices.map((d) => (
                    <tr key={d.uuid} className="border-t border-line">
                      <td className="py-1 pr-3 tabular-nums">{d.index}</td>
                      <td className="py-1 pr-3">{d.model || "NVIDIA GPU"}</td>
                      <td className="py-1 pr-3 font-mono text-xs" title={d.uuid}>
                        {shortGpuUuid(d.uuid)}
                      </td>
                      <td className="py-1 font-mono text-xs">{d.busId}</td>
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
