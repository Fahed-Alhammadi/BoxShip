import { Fragment, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams, useSearchParams } from "react-router";
import { api } from "../../api/client";
import { useHost } from "../../api/hosts";
import { useContainerRows } from "../../api/metrics";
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
import {
  Badge,
  ButtonLink,
  ErrorBanner,
  IconButton,
  IconLink,
  PageHeader,
  SearchField,
  Switch,
  table,
} from "../../components/ui";
import { yardBoxes } from "../../components/HostYard";
import { Yard } from "../../components/Yard";
import { formatPercent } from "../../components/charts/scale";
import { formatBytes } from "../../format";
import { SELF_REFUSED, STOPPED_STATES, actionsFor, formatPort, stateTone } from "./containerState";
import { PortChip } from "./PortChip";

const REFRESH_MS = 5000;
const GROUPED_KEY = "boxship-containers-grouped";

function readGrouped(): boolean {
  try {
    return localStorage.getItem(GROUPED_KEY) !== "0";
  } catch {
    return true;
  }
}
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
  const [grouped, setGroupedState] = useState(readGrouped);
  const setGrouped = (on: boolean) => {
    setGroupedState(on);
    try {
      localStorage.setItem(GROUPED_KEY, on ? "1" : "0");
    } catch {
      // storage blocked: the choice lasts until the page is left
    }
  };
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

  // Latest stored CPU and memory by container name; the columns show only when history has any.
  const metricRows = useContainerRows(hostId).data;
  const usage = useMemo(
    () => new Map((Array.isArray(metricRows) ? metricRows : []).flatMap((r) => (r?.latest ? [[r.name, r.latest] as const] : []))),
    [metricRows],
  );
  const showUsage = usage.size > 0;
  const columns = 4 + (showUsage ? 2 : 0) + (grouped ? 0 : 1);

  const boxes = useMemo(() => yardBoxes(list.data ?? [], updateIndex, host), [list.data, updateIndex, host]);
  // Rows in the order shown: piled by project like the yard, or as the engine lists them.
  const groups: [string, Container[]][] = useMemo(() => {
    if (!grouped) return [["", visible]];
    // Projects in the yard's order; containers without one share a last group.
    const piles = new Map<string, Container[]>();
    for (const c of visible) piles.set(c.composeProject, [...(piles.get(c.composeProject) ?? []), c]);
    const alone = piles.get("");
    piles.delete("");
    return [...piles.entries(), ...(alone ? ([["", alone]] as [string, Container[]][]) : [])];
  }, [grouped, visible]);

  function run(c: Container, action: ContainerAction) {
    mutation.mutate({ id: c.id, action });
  }

  const iconFor = {
    stop: Square,
    start: Play,
    restart: RotateCw,
    unpause: Play,
  } as const;

  return (
    <section className="space-y-4">
      <PageHeader
        title="Containers"
        description={
          list.data ? `${list.data.filter((c) => c.state === "running").length} running of ${list.data.length}` : undefined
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

      {boxes.length > 0 && (
        <div className="rounded-md border border-line bg-surface">
          <Yard boxes={boxes} hostId={hostId} />
        </div>
      )}

      <div className="flex flex-wrap items-center gap-3">
        <SearchField
          label="Search containers"
          placeholder="Search name, image, project…"
          value={search}
          onChange={setSearch}
        />
        <Switch
          checked={showStopped || stateFilter === "stopped"}
          disabled={!!stateFilter}
          onChange={(e) => setShowStopped(e.target.checked)}
        >
          Show stopped
        </Switch>
        <OutdatedFilter count={outdatedCount} />
        <Switch className="sm:ml-auto" checked={grouped} onChange={(e) => setGrouped(e.target.checked)}>
          Group by project
        </Switch>
      </div>

      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {actionError && <ErrorBanner onDismiss={() => setActionError(null)}>{actionError}</ErrorBanner>}

      <div className={table.wrap}>
        <table className={`${table.table} ${showUsage ? "min-w-[56rem]" : "min-w-[46rem]"}`}>
          <thead className={table.head}>
            <tr>
              <th className={table.th}>Container</th>
              <th className={table.th}>State</th>
              {showUsage && <th className={`${table.th} text-right`}>CPU</th>}
              {showUsage && <th className={`${table.th} text-right`}>Memory</th>}
              <th className={table.th}>Ports</th>
              {!grouped && <th className={table.th}>Project</th>}
              <th className={`${table.th} text-right`}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {groups.map(([group, rows]) => (
              <Fragment key={group || "all"}>
                {grouped && (
                  <tr className="border-b border-line bg-surface-2">
                    <th scope="colgroup" colSpan={columns} className="px-4 py-2 text-left text-sm font-semibold">
                      {group || "No project"}
                      <span className="ml-2 font-normal text-muted">
                        {rows.length} {rows.length === 1 ? "container" : "containers"}
                      </span>
                    </th>
                  </tr>
                )}
                {rows.map((c) => {
                  const self = isSelfContainer(host, c.id);
                  const update = updateIndex.byContainer.get(c.id);
                  const detail = `${page}/${encodeURIComponent(c.id)}`;
                  const actions = actionsFor(c.state).filter((a) => !(self && SELF_REFUSED.has(a.action)));
                  const inline = actions.filter((a) => a.action in iconFor);
                  const more = actions.filter((a) => !(a.action in iconFor));
                  return (
                    <tr key={c.id} className={table.row}>
                      <td className={`${table.td} max-w-[30rem]`}>
                        <div className="flex flex-wrap items-center gap-2">
                          <Link to={detail} className="text-base font-semibold text-fg hover:text-accent hover:underline">
                            {c.name}
                          </Link>
                          {self && <Badge tone="idle">BoxShip</Badge>}
                          <UpdateBadge hostId={hostId} targets={update ? [update] : undefined} />
                        </div>
                        <div className="font-mono text-code break-all text-muted">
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
                        </div>
                      </td>
                      <td className={table.td}>
                        <div className="flex flex-col items-start gap-0.5">
                          <Badge tone={stateTone(c.state)}>{c.state}</Badge>
                          <span className="text-xs text-muted">{c.status}</span>
                        </div>
                      </td>
                      {showUsage && (
                        <td className={`${table.td} text-right whitespace-nowrap tabular-nums`}>
                          {c.state === "running" ? formatPercent(usage.get(c.name)?.cpu) : <span className="text-muted">—</span>}
                        </td>
                      )}
                      {showUsage && (
                        <td className={`${table.td} text-right whitespace-nowrap tabular-nums`}>
                          {c.state === "running" && usage.get(c.name)?.memUsed != null ? (
                            formatBytes(usage.get(c.name)!.memUsed!)
                          ) : (
                            <span className="text-muted">—</span>
                          )}
                        </td>
                      )}
                      <td className={table.td}>
                        {c.ports.length === 0 ? (
                          <span className="text-muted">—</span>
                        ) : (
                          <div className="flex max-w-[16rem] flex-wrap gap-1">
                            {/* Docker lists a published port once per address family (0.0.0.0 and ::): show it once. */}
                            {[...new Map(c.ports.map((p) => [formatPort(p), p])).values()].map((p) => (
                              <PortChip key={formatPort(p)} port={p} />
                            ))}
                          </div>
                        )}
                      </td>
                      {!grouped && (
                        <td className={table.td}>{c.composeProject || <span className="text-muted">—</span>}</td>
                      )}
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
                                  {...(a.action === "restart"
                                    ? {}
                                    : {
                                        fill: "currentColor",
                                        className: "!size-3.5",
                                      })}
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
                                  onClick={() =>
                                    setRemoveTarget({
                                      container: c,
                                      volumes: false,
                                      force: false,
                                    })
                                  }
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
              </Fragment>
            ))}
            {list.isSuccess && visible.length === 0 && (
              <tr>
                <td colSpan={columns} className="px-3 py-10 text-center text-muted">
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
                <td colSpan={columns} className="px-3 py-10 text-center text-muted">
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
            mutation.mutate({
              id: removeTarget.container.id,
              remove: removeTarget,
            });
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
