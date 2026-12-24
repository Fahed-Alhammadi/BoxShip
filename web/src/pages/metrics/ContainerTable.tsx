import { useState } from "react";
import { Link } from "react-router";
import { useContainerRows } from "../../api/metrics";
import type { ContainerRow } from "../../api/types";
import { formatBytes } from "../../format";
import { formatPercent, formatRate } from "../../components/charts/scale";
import { Sparkline } from "../../components/Sparkline";
import { useHostAway } from "../../components/hostAway";
import { TableFrame } from "../../components/TableFrame";
import { Card, NotRefreshed, SkeletonLines, SortTh, table } from "../../components/ui";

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

/** The host's containers with their latest values and a one-hour CPU sparkline; sortable; a row opens the container's stats and history. */
export function ContainerTable({ hostId }: { hostId: string }) {
  const q = useContainerRows(hostId);
  const away = useHostAway();
  const [sort, setSort] = useState<Sort>({ key: "cpu", desc: true });
  const rows = Array.isArray(q.data) ? sortRows(q.data, sort) : [];

  const toggle = (key: SortKey) =>
    setSort((s) => (s.key === key ? { key, desc: !s.desc } : { key, desc: key !== "name" }));

  return (
    <Card title="Containers" flush>
      {q.data === undefined && q.error && <p className="px-4 py-3 text-sm text-muted">Container metrics are not available: {q.error.message}</p>}
      {q.isPending && <SkeletonLines rows={6} />}
      {q.data !== undefined && (
        <div className="p-4 empty:hidden">
          <NotRefreshed error={q.error} at={q.dataUpdatedAt} />
        </div>
      )}
      {q.data !== undefined && rows.length === 0 && (
        <p className="px-4 py-3 text-sm text-muted">{away === "new" ? "Shows up once the agent connects." : "No container samples yet. Running containers show up after the next sample."}</p>
      )}
      {rows.length > 0 && (
        <TableFrame stackBelow={640}>
          <table className={table.table}>
            <thead className={table.head}>
              <tr>
                <SortTh label="Name" k="name" sort={sort} onSort={toggle} />
                <SortTh label="CPU" k="cpu" sort={sort} onSort={toggle} right />
                <th scope="col" className={`${table.th} w-36`}>
                  CPU, last hour
                </th>
                <SortTh label="Memory" k="mem" sort={sort} onSort={toggle} right />
                <SortTh label="Network" k="net" sort={sort} onSort={toggle} right />
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => {
                const l = r.latest;
                const cpu = (r.cpu ?? []).filter((v) => Number.isFinite(v));
                const net = l && (l.netRx !== null || l.netTx !== null);
                return (
                  <tr key={r.name} className={table.row}>
                    <th scope="row" className={`${table.td} w-full max-w-28 text-left font-normal in-data-stacked:max-w-none`} data-line="1" data-grow="">
                      <div className="truncate" title={r.name}>
                        {r.containerId ? (
                          <Link className={table.name} to={`/hosts/${encodeURIComponent(hostId)}/containers/${encodeURIComponent(r.containerId)}?tab=stats`}>
                            {r.name}
                          </Link>
                        ) : (
                          <>
                            <span className="font-medium">{r.name}</span> <span className="text-xs text-muted">(not running)</span>
                          </>
                        )}
                      </div>
                    </th>
                    <td className={`${table.td} figures text-right whitespace-nowrap in-data-stacked:min-w-16 in-data-stacked:text-left`} data-line="2">
                      <span className="hidden text-muted in-data-stacked:inline">CPU </span>
                      {formatPercent(l?.cpu)}
                    </td>
                    <td className={`${table.td} py-1 in-data-stacked:mr-2 in-data-stacked:w-24`} data-line="1">
                      {cpu.length > 1 && <Sparkline values={cpu} label={`${r.name} CPU over the last hour`} tone="block h-7! text-chart-1" />}
                    </td>
                    <td className={`${table.td} figures text-right whitespace-nowrap in-data-stacked:min-w-16 in-data-stacked:text-left`} data-line="2">
                      {l?.memUsed != null ? formatBytes(l.memUsed) : "—"}
                    </td>
                    <td className={`${table.td} figures text-right whitespace-nowrap text-muted in-data-stacked:mr-2 in-data-stacked:ml-auto`} data-line="2">
                      {net ? `↓ ${formatRate(l.netRx)} ↑ ${formatRate(l.netTx)}` : "—"}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableFrame>
      )}
    </Card>
  );
}
