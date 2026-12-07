import { useState, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import { Check, Copy, Cpu } from "lucide-react";
import { shortGpuUuid, useGpuInfo } from "../../api/gpu";
import { useHost } from "../../api/hosts";
import type { Gpu } from "../../api/types";
import { GpuCard } from "../../components/GpuCard";
import { Badge, ErrorBanner, IconButton, Loading, PageHeader, panelClass } from "../../components/ui";

function Figure({ title, value, detail }: { title: string; value: ReactNode; detail?: ReactNode }) {
  return (
    <section className={`${panelClass} min-w-0 p-4`}>
      <h2 className="text-sm font-medium text-muted">{title}</h2>
      <p className="figures mt-2 text-xl font-semibold sm:text-2xl">{value}</p>
      <p className="mt-1 min-h-4 text-xs text-muted">{detail}</p>
    </section>
  );
}

function CopyId({ text, label }: { text: string; label: string }) {
  const [done, setDone] = useState(false);
  return (
    <IconButton
      label={done ? "Copied" : label}
      onClick={() => {
        void navigator.clipboard?.writeText(text).then(() => setDone(true));
      }}
    >
      {done ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
    </IconButton>
  );
}

/** What BoxShip does not read from a GPU; shown as such, never as zero. */
const NOT_REPORTED = ["Load", "Memory", "Temperature", "Power", "Fan"];

function DeviceCard({ d, ready }: { d: Gpu; ready: boolean }) {
  return (
    <li className={`${panelClass} min-w-0 overflow-hidden`}>
      <div className="flex items-start gap-3 border-l-2 border-gpu p-4">
        <Cpu aria-hidden="true" className="mt-0.5 size-5 shrink-0 text-gpu" strokeWidth={1.75} />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-base font-semibold [overflow-wrap:anywhere]">{d.model || "NVIDIA GPU"}</h3>
            <Badge tone={ready ? "ok" : "warn"}>{ready ? "Ready for containers" : "Not usable by containers"}</Badge>
          </div>
          <p className="mt-0.5 text-sm text-muted">NVIDIA · GPU {d.index}</p>
        </div>
      </div>
      <dl className="grid grid-cols-[minmax(6rem,auto)_1fr] items-center gap-x-6 gap-y-2 border-t border-line px-4 py-3 text-sm">
        <dt className="text-muted">Device ID</dt>
        <dd className="flex min-w-0 items-center gap-1">
          <span className="truncate font-mono text-code" title={d.uuid}>
            {shortGpuUuid(d.uuid)}
          </span>
          <CopyId text={d.uuid} label={`Copy the ID of GPU ${d.index}`} />
        </dd>
        <dt className="text-muted">PCI address</dt>
        <dd className="font-mono text-code">{d.busId || "—"}</dd>
      </dl>
      <dl className="grid grid-cols-2 gap-px border-t border-line bg-line sm:grid-cols-5">
        {NOT_REPORTED.map((name) => (
          <div key={name} className="bg-surface px-4 py-2.5">
            <dt className="text-xs text-muted">{name}</dt>
            <dd className="text-sm text-muted">Not reported</dd>
          </div>
        ))}
      </dl>
    </li>
  );
}

/** /hosts/:hostId/gpus: the host's GPUs and whether containers can use them. */
export function HostGpusPage() {
  const { hostId = "" } = useParams();
  const { host } = useHost(hostId);
  const q = useGpuInfo(hostId);
  const g = q.data;
  const n = g?.devices.length ?? 0;
  const base = `/hosts/${encodeURIComponent(hostId)}`;

  return (
    <div className="space-y-5">
      <PageHeader
        title="GPUs"
        description={`Graphics cards of ${host?.name ?? "this host"} and whether its containers can use them.`}
      />
      {q.isPending && <Loading />}
      {q.error && <ErrorBanner>{q.error.message}</ErrorBanner>}
      {g && (
        <>
          <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
            <Figure title="GPUs" value={g.source === "host" ? n : "—"} detail={g.source === "host" ? "found on the host" : "the host did not list them"} />
            <Figure
              title="Container access"
              value={g.available ? "Ready" : "Not ready"}
              detail={g.available ? (g.runtime ? "through the NVIDIA runtime" : "through CDI devices") : "Docker cannot hand a GPU to a container"}
            />
            <Figure title="CDI devices" value={g.cdi.length} detail={g.cdi.length ? "named by the engine" : "none named by the engine"} />
            <Figure title="Live readings" value="Not reported" detail="BoxShip does not read load, memory or temperature" />
          </div>

          {n > 0 ? (
            <section aria-labelledby="gpu-devices" className="space-y-3">
              <h2 id="gpu-devices" className="text-base font-semibold">
                Devices
              </h2>
              <ul className={`grid grid-cols-1 gap-3 ${n > 1 ? "xl:grid-cols-2" : ""}`}>
                {g.devices.map((d) => (
                  <DeviceCard key={d.uuid} d={d} ready={g.available} />
                ))}
              </ul>
            </section>
          ) : null}

          {(n > 0 || g.available) && (
          <section aria-labelledby="gpu-use" className={`${panelClass} space-y-2 p-4 text-sm`}>
            <h2 id="gpu-use" className="text-sm font-semibold">
              Giving a container a GPU
            </h2>
            <p className="text-muted">
              Choose the GPUs in a container's settings, under GPU. Access does not set memory aside and is not exclusive: several
              containers can use the same GPU. Changing it replaces the container; its volumes and settings are kept.
            </p>
            <p className="text-muted">BoxShip cannot show which containers are using a GPU right now, or how much.</p>
            <p>
              <Link to={`${base}/containers`} className="text-accent hover:underline">
                Open containers
              </Link>
            </p>
          </section>
          )}
        </>
      )}
      <GpuCard hostId={hostId} title="Docker support" devices={false} />
    </div>
  );
}
