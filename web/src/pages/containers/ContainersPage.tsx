import { useMemo, useState } from "react";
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
import { MenuButton, MenuDivider, MenuLink, RowMenu } from "../../components/RowMenu";
import { LogsViewer } from "../../components/LogsViewer";
import { RenameDialog } from "../../components/RenameDialog";
import { OutdatedFilter } from "../../components/updates/OutdatedFilter";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { Play, Plus, RotateCw, ScrollText, Square, SquareTerminal } from "lucide-react";
import { Badge, ButtonLink, ErrorBanner, IconButton, IconLink, PageHeader, SearchField, table } from "../../components/ui";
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

  const iconFor = { stop: Square, start: Play, restart: RotateCw, unpause: Play } as const;

  return (
    <section className="space-y-4">
      <PageHeader
        title="Containers"
        description={
          list.data
            ? `${list.data.filter((c) => c.state === "running").length} running of ${list.data.length}`
            : undefined
        }
        actions={
          <ButtonLink to={`${page}/new`} variant="primary">
            <Plus aria-hidden="true" />
            Create container
          </ButtonLink>
        }
      >
        {stateFilter && (
          <span className="inline-flex items-center gap-1 rounded-md bg-idle-bg px-2 py-0.5 text-xs">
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
      </PageHeader>

      <div className="flex flex-wrap items-center gap-3">
        <SearchField label="Search containers" placeholder="Search name, image, project…" value={search} onChange={setSearch} />
        <label className="flex items-center gap-1.5 text-sm">
          <input
            type="checkbox"
            className="accent-[var(--accent)]"
            checked={showStopped || stateFilter === "stopped"}
            disabled={!!stateFilter}
            onChange={(e) => setShowStopped(e.target.checked)}
          />
          Show stopped
        </label>
        <OutdatedFilter count={outdatedCount} />
      </div>

      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {actionError && <ErrorBanner onDismiss={() => setActionError(null)}>{actionError}</ErrorBanner>}

      <div className={table.wrap}>
        <table className={`${table.table} min-w-[60rem]`}>
          <thead className={table.head}>
            <tr>
              <th className={table.th}>Name</th>
              <th className={table.th}>State</th>
              <th className={table.th}>Image</th>
              <th className={table.th}>Ports</th>
              <th className={table.th}>Project</th>
              <th className={`${table.th} text-right`}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {visible.map((c) => {
              const self = isSelfContainer(host, c.id);
              const update = updateIndex.byContainer.get(c.id);
              const detail = `${page}/${encodeURIComponent(c.id)}`;
              const actions = actionsFor(c.state).filter((a) => !(self && SELF_REFUSED.has(a.action)));
              const inline = actions.filter((a) => a.action in iconFor);
              const more = actions.filter((a) => !(a.action in iconFor));
              return (
                <tr key={c.id} className={table.row}>
                  <td className={`${table.td} font-medium`}>
                    <div className="flex items-center gap-2">
                      <Link to={detail} className="text-accent hover:underline">
                        {c.name}
                      </Link>
                      {self && <Badge tone="idle">BoxShip</Badge>}
                    </div>
                  </td>
                  <td className={table.td}>
                    <div className="flex flex-col items-start gap-0.5">
                      <Badge tone={stateTone(c.state)}>{c.state}</Badge>
                      <span className="text-xs text-muted">{c.status}</span>
                    </div>
                  </td>
                  <td className={`${table.td} max-w-[22rem]`}>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-mono text-xs break-all">
                        {c.imageId ? (
                          <Link
                            to={`${hostPage}/images/${encodeURIComponent(c.imageId)}`}
                            className="hover:text-accent hover:underline"
                          >
                            {c.image}
                          </Link>
                        ) : (
                          c.image
                        )}
                      </span>
                      <UpdateBadge hostId={hostId} targets={update ? [update] : undefined} />
                    </div>
                  </td>
                  <td className={table.td}>
                    {c.ports.length === 0 ? (
                      <span className="text-muted">—</span>
                    ) : (
                      <div className="flex max-w-[16rem] flex-wrap gap-1">
                        {/* Docker lists a published port once per address family (0.0.0.0 and ::): show it once. */}
                        {[...new Map(c.ports.map((p) => [formatPort(p), p])).values()].map((p) => (
                          <span
                            key={formatPort(p)}
                            className="rounded border border-line bg-surface-2 px-1.5 font-mono text-[11px] leading-5"
                          >
                            {formatPort(p)}
                          </span>
                        ))}
                      </div>
                    )}
                  </td>
                  <td className={table.td}>{c.composeProject || <span className="text-muted">—</span>}</td>
                  <td className={`${table.td} py-1.5`}>
                    <div className="flex items-center justify-end gap-0.5">
                      {inline.map((a) => {
                        const I = iconFor[a.action as keyof typeof iconFor];
                        return (
                          <IconButton
                            key={a.action}
                            label={a.label}
                            disabled={mutation.isPending}
                            onClick={() => run(c, a.action)}
                          >
                            <I
                              aria-hidden="true"
                              // Filled stop/start glyphs: an outlined square reads as a checkbox.
                              {...(a.action === "restart" ? {} : { fill: "currentColor", className: "!size-3.5" })}
                            />
                          </IconButton>
                        );
                      })}
                      <IconButton label="Logs" onClick={() => setLogsFor(c)}>
                        <ScrollText aria-hidden="true" />
                      </IconButton>
                      <IconLink to={`${detail}?tab=console`} label="Console">
                        <SquareTerminal aria-hidden="true" />
                      </IconLink>
                      <RowMenu label={`More actions for ${c.name}`}>
                        {more.map((a) => (
                          <MenuButton
                            key={a.action}
                            danger={a.danger}
                            disabled={mutation.isPending}
                            onClick={() => (a.action === "kill" ? setKillTarget(c) : run(c, a.action))}
                          >
                            {a.label}
                          </MenuButton>
                        ))}
                        {!self && <MenuLink to={`${detail}/edit`}>Edit</MenuLink>}
                        <MenuLink to={`${detail}/duplicate`}>Duplicate</MenuLink>
                        <MenuButton onClick={() => setRenameFor(c)}>Rename</MenuButton>
                        {!self && (
                          <>
                            <MenuDivider />
                            <MenuButton
                              danger
                              disabled={mutation.isPending}
                              onClick={() => setRemoveTarget({ container: c, volumes: false, force: false })}
                            >
                              Remove
                            </MenuButton>
                          </>
                        )}
                      </RowMenu>
                    </div>
                  </td>
                </tr>
              );
            })}
            {list.isSuccess && visible.length === 0 && (
              <tr>
                <td colSpan={6} className="px-3 py-10 text-center text-muted">
                  {list.data.length === 0 ? (
                    <div className="space-y-3">
                      <p>No containers on this host yet.</p>
                      <div className="flex flex-wrap justify-center gap-2">
                        <ButtonLink to={`${page}/new`} variant="primary">
                          Create container
                        </ButtonLink>
                        <ButtonLink to={`${hostPage}/images?pull=1`}>Pull image</ButtonLink>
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
                <td colSpan={6} className="px-3 py-10 text-center text-muted">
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
