import { Link } from "react-router";
import { useContainerList } from "../../api/containers";
import { useContainerRows } from "../../api/metrics";
import type { Container } from "../../api/types";
import { isOutdated, useUpdateIndex } from "../../api/updates";
import { formatBytes, sentenceCase } from "../../format";
import { formatNumber } from "../charts/scale";
import { concerns } from "../NeedsAttention";
import { Badge, WrappingRef, type Tone } from "../ui";

const MAX_SHOWN = 8;

interface Row {
  c: Container;
  /** Lower comes first. */
  rank: number;
  label: string;
  tone: Tone;
}

const stateTone: Record<string, Tone> = { running: "ok", paused: "warn", restarting: "warn", dead: "bad" };

/**
 * The containers to look at first: the ones in trouble, then the ones with
 * an update ready, then stopped ones, then the rest by name.
 */
export function ContainersCard({ hostId }: { hostId: string }) {
  const list = useContainerList(hostId, { refetchInterval: 15_000 });
  const usage = useContainerRows(hostId);
  const updates = useUpdateIndex(hostId);
  const base = `/hosts/${encodeURIComponent(hostId)}/containers`;

  const all = Array.isArray(list.data) ? list.data : [];
  const trouble = new Map(concerns(all).map((x, i) => [x.id, { ...x, i }]));
  const rows: Row[] = all
    .map((c): Row => {
      const t = trouble.get(c.id);
      if (t) return { c, rank: t.i, label: t.what, tone: t.tone };
      if (isOutdated(updates.byContainer.get(c.id))) return { c, rank: 1000, label: "Update ready", tone: "warn" };
      if (c.state !== "running") return { c, rank: 2000, label: sentenceCase(c.state), tone: stateTone[c.state] ?? "idle" };
      return { c, rank: 3000, label: "Running", tone: "ok" };
    })
    .sort((a, b) => a.rank - b.rank || a.c.name.localeCompare(b.c.name));
  const use = new Map((Array.isArray(usage.data) ? usage.data : []).map((r) => [r.name, r.latest]));
  const waiting = rows.filter((r) => r.rank < 2000).length;

  return (
    <section aria-labelledby="dash-containers" className="min-w-0 rounded-lg border border-line bg-surface">
      <div className="flex min-h-14 items-center justify-between gap-3 border-b border-line px-5 py-3">
        <div className="flex min-w-0 items-center gap-2.5">
          <h2 id="dash-containers" className="text-base font-semibold">
            Containers
          </h2>
          {waiting > 0 && <Badge tone="warn">{waiting} to look at</Badge>}
        </div>
        <Link to={base} className="shrink-0 text-sm font-medium text-accent hover:underline">
          View all
        </Link>
      </div>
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
          <table className="w-full min-w-[34rem] text-left text-sm">
            <thead className="border-b border-line text-xs text-muted">
              <tr>
                <th className="px-5 py-2.5 font-medium">Name</th>
                <th className="px-3 py-2 font-medium">State</th>
                <th className="px-3 py-2 font-medium">Image</th>
                <th className="px-3 py-2 text-right font-medium">CPU</th>
                <th className="px-5 py-2.5 text-right font-medium">Memory</th>
              </tr>
            </thead>
            <tbody>
              {rows.slice(0, MAX_SHOWN).map(({ c, label, tone }) => {
                const u = use.get(c.name);
                return (
                  <tr key={c.id} className="border-b border-line last:border-0 hover:bg-surface-2">
                    <td className="px-5 py-3">
                      <Link to={`${base}/${encodeURIComponent(c.id)}`} className="font-medium hover:text-accent hover:underline">
                        {c.name}
                      </Link>
                    </td>
                    <td className="px-3 py-2.5">
                      <Badge tone={tone}>{label}</Badge>
                    </td>
                    <td className="max-w-64 px-3 py-2.5 font-mono text-code text-muted">
                      <span className="line-clamp-1" title={c.image}>
                        <WrappingRef text={c.image} />
                      </span>
                    </td>
                    <td className="figures px-3 py-2.5 text-right">{u?.cpu != null ? `${formatNumber(u.cpu)} %` : "—"}</td>
                    <td className="figures px-5 py-3 text-right">{u?.memUsed != null ? formatBytes(u.memUsed) : "—"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {rows.length > MAX_SHOWN && (
        <p className="border-t border-line px-5 py-3 text-xs text-muted">
          Showing {MAX_SHOWN} of {rows.length}, the ones that need a look first.
        </p>
      )}
    </section>
  );
}
