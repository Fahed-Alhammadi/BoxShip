import { Link } from "react-router";
import { FolderOpen, Layers } from "lucide-react";
import { useStacks } from "../../api/stacks";
import type { StackStatus } from "../../api/types";
import { panelClass, SkeletonLines } from "../../components/ui";

const dot: Record<StackStatus, string> = {
  running: "rounded-full bg-dot-ok",
  partial: "rounded-[1px] bg-dot-warn",
  stopped: "rounded-full border-[1.5px] border-dot-idle",
  "not-deployed": "rounded-full border-[1.5px] border-dot-idle",
  unknown: "rounded-full border-[1.5px] border-dot-idle",
};
const says: Record<StackStatus, string> = { running: "running", partial: "partly running", stopped: "stopped", "not-deployed": "not deployed", unknown: "state not known" };

/** The other stacks of the host beside the open one, to go from one to the next. From 1440 px on; below that the list of stacks is one step back. */
export function StackExplorer({ hostId, current }: { hostId: string; current: string }) {
  const list = useStacks(hostId);
  const base = `/hosts/${encodeURIComponent(hostId)}/stacks`;
  const own = list.data?.stacks ?? [];
  const external = list.data?.external ?? [];
  const row = (key: string, to: string, status: StackStatus, up: number, all: number) => {
    const here = key === current;
    return (
      <li key={key}>
        <Link
          to={to}
          aria-current={here ? "page" : undefined}
          className={`flex min-h-9 items-center gap-2 px-4 text-sm transition-colors focus-visible:-outline-offset-2 ${here ? "bg-accent-soft font-semibold text-accent" : "hover:bg-surface-2"}`}
        >
          <span aria-hidden="true" className={`size-1.5 shrink-0 ${dot[status]}`} />
          <span className="min-w-0 flex-1 truncate" title={key}>
            {key}
          </span>
          <span className="sr-only">, {says[status]}, </span>
          <span className="figures text-xs font-normal text-muted">
            {up}/{all}
          </span>
        </Link>
      </li>
    );
  };
  const head = "flex items-center gap-2 border-line px-4 py-2 text-xs font-medium text-muted";
  return (
    <nav aria-label="Stacks of this host" className={`hidden overflow-hidden min-[90rem]:block ${panelClass}`}>
      {list.isPending ? (
        <SkeletonLines rows={6} />
      ) : (
        <>
          <p className={`${head} border-b`}>
            <Layers aria-hidden="true" className="size-3.5" />
            Managed by BoxShip
          </p>
          <ul>{own.map((s) => row(s.name, `${base}/${encodeURIComponent(s.name)}`, s.status, s.runningCount, s.containerCount))}</ul>
          {external.length > 0 && (
            <>
              <p className={`${head} border-y`}>
                <FolderOpen aria-hidden="true" className="size-3.5" />
                External
              </p>
              <ul>{external.map((x) => row(x.project, `${base}/external/${encodeURIComponent(x.project)}`, x.status, x.runningCount, x.containerCount))}</ul>
            </>
          )}
        </>
      )}
    </nav>
  );
}
