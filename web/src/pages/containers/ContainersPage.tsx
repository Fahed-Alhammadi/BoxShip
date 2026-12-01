import { useMemo, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useSearchParams } from "react-router";
import { api } from "../../api/client";
import { useHost } from "../../api/hosts";
import { isOutdated, useOutdatedOnly, useUpdateIndex } from "../../api/updates";
import {
  isSelfContainer,
  normalizeContainer,
  type Container,
  type ContainerAction,
  type RawContainer,
} from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { LogsViewer } from "../../components/LogsViewer";
import { RenameDialog } from "../../components/RenameDialog";
import { OutdatedFilter } from "../../components/updates/OutdatedFilter";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { Badge, Button, ErrorBanner, inputClass } from "../../components/ui";
import { SELF_REFUSED, STOPPED_STATES, actionsFor, formatPort, stateTone } from "./containerState";

const REFRESH_MS = 5000;
/** `?state=` filters linked from the host overview. */
const STATE_FILTERS = ["running", "paused", "stopped"] as const;
type StateFilter = (typeof STATE_FILTERS)[number];

function matchesState(c: Container, f: StateFilter): boolean {
  return f === "stopped" ? STOPPED_STATES.has(c.state) : c.state === f;
}

interface RemoveTarget {
  container: Container;
  volumes: boolean;
  force: boolean;
}

export function ContainersPage() {
  const { hostId = "" } = useParams();
  const { host } = useHost(hostId);
  const [params, setParams] = useSearchParams();
  const rawState = params.get("state");
  const stateFilter = STATE_FILTERS.find((f) => f === rawState);
  const queryClient = useQueryClient();
  const [search, setSearch] = useState("");
  const [showStopped, setShowStopped] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);
  const [killTarget, setKillTarget] = useState<Container | null>(null);
  const [removeTarget, setRemoveTarget] = useState<RemoveTarget | null>(null);
  const [logsFor, setLogsFor] = useState<Container | null>(null);
  const [renameFor, setRenameFor] = useState<Container | null>(null);
  const updateIndex = useUpdateIndex(hostId);
  const [outdatedOnly] = useOutdatedOnly();

  const base = `/hosts/${encodeURIComponent(hostId)}/containers`;
  const page = base; // in-app route prefix (same shape as the API path)
  const hostPage = `/hosts/${encodeURIComponent(hostId)}`;
  const listKey = ["containers", hostId];

  const list = useQuery({
    queryKey: listKey,
    queryFn: () => api.get<RawContainer[]>(`${base}?all=1`),
    select: (rows) => rows.map(normalizeContainer),
    refetchInterval: REFRESH_MS,
    refetchIntervalInBackground: false, // pause while the tab is hidden
  });

  const mutation = useMutation({
    mutationFn: (req: { id: string; action: ContainerAction } | { id: string; remove: RemoveTarget }) => {
      if ("action" in req) return api.post<void>(`${base}/${encodeURIComponent(req.id)}/${req.action}`);
      const q = new URLSearchParams();
      if (req.remove.force) q.set("force", "1");
      if (req.remove.volumes) q.set("volumes", "1");
      const qs = q.size ? `?${q}` : "";
      return api.del(`${base}/${encodeURIComponent(req.id)}${qs}`);
    },
    onMutate: () => setActionError(null),
    onError: (err) => setActionError(err.message),
    // Refetch on success and on failure: a 404 means the list is stale.
    onSettled: () => queryClient.invalidateQueries({ queryKey: listKey }),
  });

  const outdatedCount = (list.data ?? []).filter((c) => isOutdated(updateIndex.byContainer.get(c.id))).length;
  const visible = useMemo(() => {
    const needle = search.trim().toLowerCase();
    return (list.data ?? []).filter((c) => {
      if (outdatedOnly && !isOutdated(updateIndex.byContainer.get(c.id))) return false;
      if (stateFilter) {
        if (!matchesState(c, stateFilter)) return false;
      } else if (!showStopped && STOPPED_STATES.has(c.state)) return false;
      if (!needle) return true;
      return [c.name, c.image, c.composeProject, c.id].some((f) => f.toLowerCase().includes(needle));
    });
  }, [list.data, search, showStopped, stateFilter, outdatedOnly, updateIndex]);

  function run(c: Container, action: ContainerAction) {
    mutation.mutate({ id: c.id, action });
  }

  return (
    <section className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-base font-semibold">Containers</h2>
          {stateFilter && (
            <span className="inline-flex items-center gap-1 rounded-full bg-idle-bg px-2 py-0.5 text-xs">
              {stateFilter} only
              <button
                type="button"
                aria-label="Clear state filter"
                className="cursor-pointer font-bold"
                onClick={() =>
                  setParams((p) => {
                    const n = new URLSearchParams(p);
                    n.delete("state");
                    return n;
                  })
                }
              >
                ×
              </button>
            </span>
          )}
          <Link
            to={`${page}/new`}
            className="rounded-md border border-transparent bg-accent px-2.5 py-1 text-xs font-medium text-accent-fg hover:opacity-90"
          >
            Create container
          </Link>
        </div>
        <div className="flex items-center gap-4">
          <OutdatedFilter count={outdatedCount} />
          <label className="flex items-center gap-1.5 text-sm">
            <input
              type="checkbox"
              checked={showStopped || stateFilter === "stopped"}
              disabled={!!stateFilter}
              onChange={(e) => setShowStopped(e.target.checked)}
            />
            Show stopped
          </label>
          <input
            type="search"
            aria-label="Search containers"
            placeholder="Search name, image, project…"
            className={`${inputClass} w-64 max-w-full`}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
        </div>
      </div>

      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {actionError && <ErrorBanner onDismiss={() => setActionError(null)}>{actionError}</ErrorBanner>}

      <div className="overflow-x-auto rounded-lg border border-line bg-surface">
        <table className="w-full min-w-[56rem] text-left text-sm">
          <thead className="border-b border-line text-xs text-muted uppercase">
            <tr>
              <th className="px-3 py-2 font-medium">Name</th>
              <th className="px-3 py-2 font-medium">Image</th>
              <th className="px-3 py-2 font-medium">State</th>
              <th className="px-3 py-2 font-medium">Status</th>
              <th className="px-3 py-2 font-medium">Ports</th>
              <th className="px-3 py-2 font-medium">Project</th>
              <th className="px-3 py-2 font-medium">Actions</th>
            </tr>
          </thead>
          <tbody>
            {visible.map((c) => {
              const self = isSelfContainer(host, c.id);
              const update = updateIndex.byContainer.get(c.id);
              const detail = `${page}/${encodeURIComponent(c.id)}`;
              return (
                <tr key={c.id} className="border-b border-line last:border-0 hover:bg-bg">
                  <td className="px-3 py-2 font-medium">
                    <Link to={detail} className="hover:text-accent hover:underline">
                      {c.name}
                    </Link>
                    {self && (
                      <span className="ml-2">
                        <Badge tone="idle">BoxShip</Badge>
                      </span>
                    )}
                  </td>
                  <td className="px-3 py-2 font-mono text-xs break-all">
                    {c.imageId ? (
                      <Link to={`${hostPage}/images/${encodeURIComponent(c.imageId)}`} className="hover:text-accent hover:underline">
                        {c.image}
                      </Link>
                    ) : (
                      c.image
                    )}
                    <UpdateBadge hostId={hostId} targets={update ? [update] : undefined} />
                  </td>
                  <td className="px-3 py-2">
                    <Badge tone={stateTone(c.state)}>{c.state}</Badge>
                  </td>
                  <td className="px-3 py-2 text-muted">{c.status}</td>
                  <td className="px-3 py-2 font-mono text-xs">
                    {c.ports.length === 0 ? "—" : c.ports.map((p) => <div key={formatPort(p) + p.ip}>{formatPort(p)}</div>)}
                  </td>
                  <td className="px-3 py-2">{c.composeProject || "—"}</td>
                  <td className="px-3 py-2">
                    <div className="flex gap-1">
                      {actionsFor(c.state)
                        .filter((a) => !(self && SELF_REFUSED.has(a.action)))
                        .map((a) => (
                        <Button
                          key={a.action}
                          variant={a.danger ? "danger" : "default"}
                          disabled={mutation.isPending}
                          onClick={() => (a.action === "kill" ? setKillTarget(c) : run(c, a.action))}
                        >
                          {a.label}
                        </Button>
                      ))}
                      <Button onClick={() => setLogsFor(c)}>Logs</Button>
                      {!self && (
                        <Button
                          variant="danger"
                          disabled={mutation.isPending}
                          onClick={() => setRemoveTarget({ container: c, volumes: false, force: false })}
                        >
                          Remove
                        </Button>
                      )}
                      <RowMenu label={`More actions for ${c.name}`}>
                        <MenuLink to={`${detail}?tab=console`}>Console</MenuLink>
                        {!self && <MenuLink to={`${detail}/edit`}>Edit</MenuLink>}
                        <MenuLink to={`${detail}/duplicate`}>Duplicate</MenuLink>
                        <MenuButton onClick={() => setRenameFor(c)}>Rename</MenuButton>
                      </RowMenu>
                    </div>
                  </td>
                </tr>
              );
            })}
            {list.isSuccess && visible.length === 0 && (
              <tr>
                <td colSpan={7} className="px-3 py-6 text-center text-muted">
                  {list.data.length === 0 ? (
                    <div className="space-y-3">
                      <p>No containers on this host yet.</p>
                      <div className="flex flex-wrap justify-center gap-2">
                        <Link
                          to={`${page}/new`}
                          className="rounded-md border border-transparent bg-accent px-2.5 py-1 text-xs font-medium text-accent-fg hover:opacity-90"
                        >
                          Create container
                        </Link>
                        <Link
                          to={`${hostPage}/images?pull=1`}
                          className="rounded-md border border-line bg-surface px-2.5 py-1 text-xs font-medium text-fg hover:bg-idle-bg"
                        >
                          Pull image
                        </Link>
                      </div>
                    </div>
                  ) : (
                    "No containers match. Clear the search or show stopped containers."
                  )}
                </td>
              </tr>
            )}
            {list.isPending && (
              <tr>
                <td colSpan={7} className="px-3 py-6 text-center text-muted">
                  Loading…
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {killTarget && (
        <ConfirmDialog
          title={`Kill ${killTarget.name}?`}
          confirmLabel="Kill"
          danger
          onCancel={() => setKillTarget(null)}
          onConfirm={() => {
            run(killTarget, "kill");
            setKillTarget(null);
          }}
        >
          <p>This sends SIGKILL immediately, without a graceful shutdown.</p>
        </ConfirmDialog>
      )}

      {removeTarget && (
        <ConfirmDialog
          title={`Remove ${removeTarget.container.name}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setRemoveTarget(null)}
          onConfirm={() => {
            mutation.mutate({ id: removeTarget.container.id, remove: removeTarget });
            setRemoveTarget(null);
          }}
        >
          <p>The container is deleted and cannot be recovered.</p>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={removeTarget.volumes}
              onChange={(e) => setRemoveTarget({ ...removeTarget, volumes: e.target.checked })}
            />
            Also remove anonymous volumes
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={removeTarget.force}
              onChange={(e) => setRemoveTarget({ ...removeTarget, force: e.target.checked })}
            />
            Force (kill first if running)
          </label>
        </ConfirmDialog>
      )}

      {logsFor && <LogsViewer hostId={hostId} container={logsFor} onClose={() => setLogsFor(null)} />}
      {renameFor && (
        <RenameDialog
          hostId={hostId}
          container={renameFor}
          onClose={() => setRenameFor(null)}
          onRenamed={() => queryClient.invalidateQueries({ queryKey: listKey })}
        />
      )}
    </section>
  );
}

/** Small disclosure menu of links for one row. */
function RowMenu({ label, children }: { label: string; children: ReactNode }) {
  return (
    <details className="relative">
      <summary
        aria-label={label}
        className="inline-flex cursor-pointer list-none items-center rounded-md border border-line bg-surface px-2 py-1 text-xs font-medium hover:bg-idle-bg"
      >
        ⋯
      </summary>
      <div className="absolute right-0 z-10 mt-1 flex min-w-32 flex-col rounded-md border border-line bg-surface py-1 shadow-lg">
        {children}
      </div>
    </details>
  );
}

function MenuLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link to={to} className="px-3 py-1.5 text-sm hover:bg-idle-bg">
      {children}
    </Link>
  );
}

function MenuButton({ onClick, children }: { onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      className="cursor-pointer px-3 py-1.5 text-left text-sm hover:bg-idle-bg"
      onClick={(e) => {
        e.currentTarget.closest("details")?.removeAttribute("open");
        onClick();
      }}
    >
      {children}
    </button>
  );
}
