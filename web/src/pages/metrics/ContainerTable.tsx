import { useState } from "react";
import { Link } from "react-router";
import { useContainerRows } from "../../api/metrics";
import type { ContainerRow } from "../../api/types";
import { formatBytes } from "../../format";
import { formatPercent, formatRate } from "../../components/charts/scale";
import { Sparkline } from "../../components/Sparkline";
import { table, Loading } from "../../components/ui";

export type SortKey = "name" | "cpu" | "mem" | "net";
export interface Sort {
  key: SortKey;
  desc: boolean;
}

function num(v: number | null | undefined): number {
  return typeof v === "number" && Number.isFinite(v) ? v : -1;
}

function sortValue(r: ContainerRow, key: Exclude<SortKey, "name">): number {
  const l = r.latest;
  if (!l) return -1;
  if (key === "cpu") return num(l.cpu);
  if (key === "mem") return num(l.memUsed);
  return l.netRx === null && l.netTx === null ? -1 : num(l.netRx) + num(l.netTx);
}

/** Sorted copy of the rows; missing values sort last whatever the direction, ties by name. */
export function sortRows(rows: ContainerRow[], s: Sort): ContainerRow[] {
  const byName = (a: ContainerRow, b: ContainerRow) => a.name.localeCompare(b.name);
  return [...rows].sort((a, b) => {
    if (s.key === "name") return s.desc ? -byName(a, b) : byName(a, b);
    const va = sortValue(a, s.key);
    const vb = sortValue(b, s.key);
    if (va < 0 || vb < 0) return va < 0 && vb < 0 ? byName(a, b) : va < 0 ? 1 : -1;
    return (s.desc ? vb - va : va - vb) || byName(a, b);
  });
}

const columns: { key: SortKey; label: string }[] = [
  { key: "name", label: "Name" },
  { key: "cpu", label: "CPU" },
  { key: "mem", label: "Memory" },
  { key: "net", label: "Network" },
];

/** The host's containers with their latest values and a one-hour CPU sparkline; sortable; a row opens the container's stats and history. */
export function ContainerTable({ hostId }: { hostId: string }) {
  const q = useContainerRows(hostId);
  const [sort, setSort] = useState<Sort>({ key: "cpu", desc: true });
  const rows = Array.isArray(q.data) ? sortRows(q.data, sort) : [];

  const toggle = (key: SortKey) =>
    setSort((s) => (s.key === key ? { key, desc: !s.desc } : { key, desc: key !== "name" }));

  return (
    <section aria-labelledby="metrics-containers" className="rounded-lg border border-line bg-surface">
      <h3 id="metrics-containers" className="px-4 pt-3.5 pb-3 text-sm font-semibold">
        Containers
      </h3>
      {q.isPending && <Loading className="px-4 pb-4" />}
      {q.error && <p className="px-4 pb-4 text-sm text-muted">Container metrics are not available: {q.error.message}</p>}
      {q.data !== undefined && !q.error && rows.length === 0 && (
        <p className="px-4 pb-4 text-sm text-muted">No container samples yet. Running containers show up after the next sample.</p>
      )}
      {rows.length > 0 && (
        <div className="overflow-x-auto border-t border-line">
          <table className={`${table.table} min-w-[36rem]`}>
            <thead className={table.head}>
              <tr>
                {columns.map((c) => (
                  <th
                    key={c.key}
                    scope="col"
                    className={table.th}
                    aria-sort={sort.key === c.key ? (sort.desc ? "descending" : "ascending") : "none"}
                  >
                    <button type="button" className="-my-2 inline-flex min-h-10 cursor-pointer items-center gap-1 hover:text-fg lg:my-0 lg:min-h-0" onClick={() => toggle(c.key)}>
                      {c.label}
                      <span aria-hidden="true" className="w-2">
                        {sort.key === c.key ? (sort.desc ? "↓" : "↑") : ""}
                      </span>
                    </button>
                  </th>
                ))}
                <th scope="col" className={table.th}>
                  Last hour
                </th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => {
                const l = r.latest;
                const cpu = (r.cpu ?? []).filter((v) => Number.isFinite(v));
                return (
                  <tr key={r.name} className={table.row}>
                    <th scope="row" className={`${table.td} max-w-56 truncate font-medium`}>
                      {r.containerId ? (
                        <Link
                          className="text-accent hover:underline"
                          to={`/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(r.containerId)}?tab=stats`}
                        >
                          {r.name}
                        </Link>
                      ) : (
                        <>
                          {r.name} <span className="text-xs font-normal text-muted">(not running)</span>
                        </>
                      )}
                    </th>
                    <td className={`${table.td} tabular-nums`}>{formatPercent(l?.cpu)}</td>
                    <td className={`${table.td} tabular-nums`}>
                      {l?.memUsed != null ? formatBytes(l.memUsed) : "—"}
                    </td>
                    <td className={`${table.td} whitespace-nowrap tabular-nums`}>
                      {l && (l.netRx !== null || l.netTx !== null) ? `↓ ${formatRate(l.netRx)} ↑ ${formatRate(l.netTx)}` : "—"}
                    </td>
                    <td className="w-32 px-3 py-1">
                      {cpu.length > 1 ? <Sparkline values={cpu} label={`${r.name} CPU over the last hour`} /> : <span className="text-xs text-muted">—</span>}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
