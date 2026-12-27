import type { HostMetrics, MetricsRange } from "../../api/types";
import { formatBytes } from "../../format";
import { LazyTimeSeriesChart } from "../charts/LazyTimeSeriesChart";
import { column, timeWindow } from "./ContainerHistory";

/** A host's stored history as four charts: CPU, memory, disk and network. Gaps stay gaps. */
export function HistoryCharts({ data, range, nowSec }: { data: HostMetrics; range: MetricsRange; nowSec: number }) {
  const points = Array.isArray(data.host?.points) ? data.host.points : [];
  const step = data.host?.step ?? 60;
  const times = points.map((p) => p.t);
  const { from, to } = timeWindow(points, step, range, nowSec);
  const common = { times, step, from, to };
  const memTotal = [...points].reverse().find((p) => p.memTotal)?.memTotal ?? undefined;
  const diskTotal = [...points].reverse().find((p) => p.diskTotal)?.diskTotal ?? undefined;
  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <LazyTimeSeriesChart {...common} color="cpu" title="CPU" unit="percent" top={100} detail="of all CPUs" series={[{ key: "cpu", label: "CPU", values: column(points, "cpu") }]} />
      <LazyTimeSeriesChart
        {...common}
        color="mem"
        title="Memory"
        unit="bytes"
        top={memTotal}
        detail={memTotal ? `of ${formatBytes(memTotal)}` : undefined}
        series={[{ key: "mem", label: "Used", values: column(points, "memUsed") }]}
      />
      <LazyTimeSeriesChart
        {...common}
        color="disk"
        title="Disk"
        unit="bytes"
        top={diskTotal}
        detail={diskTotal ? `Docker data, of ${formatBytes(diskTotal)}` : "Docker data"}
        series={[{ key: "disk", label: "Used", values: column(points, "diskUsed") }]}
      />
      <LazyTimeSeriesChart
        {...common}
        color="net"
        title="Network"
        unit="rate"
        series={[
          { key: "rx", label: "In", values: column(points, "netRx") },
          { key: "tx", label: "Out", values: column(points, "netTx") },
        ]}
      />
    </div>
  );
}
