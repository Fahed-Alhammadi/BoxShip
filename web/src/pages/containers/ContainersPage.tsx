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
  type Port,
  type RawContainer,
} from "../../api/types";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { MenuButton, MenuDivider, MenuLink, RowMenu } from "../../components/RowMenu";
import { LogsViewer } from "../../components/LogsViewer";
import { RenameDialog } from "../../components/RenameDialog";
import { BulkBar, SelectAllCell, SelectCell, useBulk, useSelection } from "../../components/Selection";
import { OutdatedFilter } from "../../components/updates/OutdatedFilter";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { Layers, Play, Plus, RotateCw, ScrollText, Square, SquareTerminal, Trash2, Box } from "lucide-react";
import { concerns } from "../../components/NeedsAttention";
import { Badge, Button, ButtonLink, ErrorBanner, IconButton, IconLink, PageHeader, panelClass, SearchField, Switch, table, TableMessage, Notice, FilterToggle, FilterSelect, SortTh, sortRows, useSort } from "../../components/ui";
import { yardBoxes } from "../../components/HostYard";
import { Yard } from "../../components/Yard";
import { formatPercent } from "../../components/charts/scale";
import { formatBytes, sentenceCase } from "../../format";
import { SELF_REFUSED, STOPPED_STATES, actionsFor, formatPort, stateTone } from "./containerState";
import { PortChip } from "./PortChip";
import { hostLinkAddress } from "./portLink";

const REFRESH_MS = 5000;
const GROUPED_KEY = "boxship-containers-grouped";
const NOUN = ["container", "containers"] as const;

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

const HEALTHS = ["any", "healthy", "unhealthy", "none"] as const;
type HealthFilter = (typeof HEALTHS)[number];

/** A container's health as the engine's status line tells it ("Up 2 days (healthy)"). */
function healthOf(c: Container): Exclude<HealthFilter, "any"> | "starting" {
  if (c.status.includes("(unhealthy)")) return "unhealthy";
  if (c.status.includes("(healthy)")) return "healthy";
  if (c.status.includes("(health: starting)")) return "starting";
  return "none";
}

type SortKey = "name" | "state" | "cpu" | "memory";

/** Row cells: tighter than the shared table so a host's containers fit on one screen. */
const cell = "px-4 py-3.5 first:pl-5";
const th = "px-4 py-3 font-semibold whitespace-nowrap";
/** Room for the name and image, so the actions stay in view at a laptop width. */
const nameWidth = "max-w-[15rem] 2xl:max-w-[26rem]";
/** Ports shown in a row before the rest fold into "+N". */
const PORTS_SHOWN = 2;

/** A container's ports on one line: published ones first, the rest behind "+N" (listed in its tooltip). */
function PortList({ ports, address }: { ports: Port[]; address: string }) {
  if (ports.length === 0) return <span className="text-muted">—</span>;
  // Docker lists a published port once per address family (0.0.0.0 and ::): show it once.
  const unique = [...new Map(ports.map((p) => [formatPort(p), p])).values()].sort(
    (a, b) => Number(!!b.public) - Number(!!a.public),
  );
  const rest = unique.slice(PORTS_SHOWN);
  return (
    <div className="flex max-w-[14rem] flex-wrap items-center gap-1 2xl:max-w-none">
      {unique.slice(0, PORTS_SHOWN).map((p) => (
        <PortChip key={formatPort(p)} port={p} address={address} />
      ))}
      {rest.length > 0 && (
        <span className="text-xs text-muted" title={rest.map(formatPort).join("\n")}>
          +{rest.length}
        </span>
      )}
    </div>
  );
}

interface RemoveTarget {
  container: Container;
  volumes: boolean;
}

/** Remove always stops a running container first (`stop=1`), so it never ends in "stop it first". */
function removeQuery(volumes: boolean): string {
  return volumes ? "?stop=1&volumes=1" : "?stop=1";
}

export function ContainersPage() {
  const { hostId = "" } = useParams();
  const { host } = useHost(hostId);
  const [params, setParams] = useSearchParams();
  const rawState = params.get("state");
  const stateFilter = STATE_FILTERS.find((f) => f === rawState);
  const queryClient = useQueryClient();
  // Search and filters live in the address, so going back from a container returns to the same list.
  const search = params.get("q") ?? "";
  // "-" stands for containers outside any compose project (a project name never starts with "-").
  const stackParam = params.get("stack");
  const stack = stackParam === null ? null : stackParam === "-" ? "" : stackParam;
  const health = HEALTHS.find((h) => h === params.get("health")) ?? "any";
  const setParam = (key: string, value: string) =>
    setParams(
      (p) => {
        const n = new URLSearchParams(p);
        if (value) n.set(key, value);
        else n.delete(key);
        return n;
      },
      { replace: true },
    );
  const setSearch = (v: string) => setParam("q", v);
  const [showStopped, setShowStopped] = useState(false);
  const [sort, onSort] = useSort<SortKey>(["cpu", "memory"]);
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
  const [notice, setNotice] = useState<string | null>(null);
  const [bulkRemove, setBulkRemove] = useState<{ volumes: boolean } | null>(null);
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
      return api.del(`${base}/${encodeURIComponent(req.id)}${removeQuery(req.remove.volumes)}`);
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
      if (stack !== null && c.composeProject !== stack) return false;
      if (health !== "any" && healthOf(c) !== health) return false;
      if (stateFilter) {
        if (!matchesState(c, stateFilter)) return false;
      } else if (!showStopped && STOPPED_STATES.has(c.state)) return false;
      if (!needle) return true;
      return [c.name, c.image, c.composeProject, c.id].some((f) => f.toLowerCase().includes(needle));
    });
  }, [list.data, search, showStopped, stateFilter, outdatedOnly, updateIndex, stack, health]);

  // The compose projects on the host, for the stack filter.
  const projects = useMemo(() => {
    const counts = new Map<string, number>();
    for (const c of list.data ?? []) counts.set(c.composeProject, (counts.get(c.composeProject) ?? 0) + 1);
    return [...counts.entries()].sort(([a], [b]) => (a === "" ? 1 : b === "" ? -1 : a.localeCompare(b)));
  }, [list.data]);
  // What is wrong with a container, by ID: crashed and unhealthy ones are marked in the list.
  const trouble = useMemo(() => new Map(concerns(list.data ?? []).map((x) => [x.id, x])), [list.data]);

  // Latest stored CPU and memory by container name; the columns show only when history has any.
  const metricRows = useContainerRows(hostId).data;
  const usage = useMemo(
    () => new Map((Array.isArray(metricRows) ? metricRows : []).flatMap((r) => (r?.latest ? [[r.name, r.latest] as const] : []))),
    [metricRows],
  );
  const showUsage = usage.size > 0;
  const columns = 5 + (showUsage ? 2 : 0) + (grouped ? 0 : 1);

  const linkAddress = hostLinkAddress(host);
  const boxes = useMemo(() => yardBoxes(list.data ?? [], updateIndex, host), [list.data, updateIndex, host]);
  // Rows in the order shown: piled by project like the yard, or as the engine lists them.
  const groups: [string, Container[]][] = useMemo(() => {
    const sorted = sortRows(visible, sort, {
      name: (c) => c.name,
      state: (c) => c.state,
      cpu: (c) => usage.get(c.name)?.cpu,
      memory: (c) => usage.get(c.name)?.memUsed,
    });
    if (!grouped) return [["", sorted]];
    // Projects in the yard's order; containers without one share a last group.
    const piles = new Map<string, Container[]>();
    for (const c of sorted) piles.set(c.composeProject, [...(piles.get(c.composeProject) ?? []), c]);
    const alone = piles.get("");
    piles.delete("");
    return [...piles.entries(), ...(alone ? ([["", alone]] as [string, Container[]][]) : [])];
  }, [grouped, visible, sort, usage]);

  // Ticked rows, in the order shown, and what each bulk action applies to.
  const shown = useMemo(() => groups.flatMap(([, rows]) => rows), [groups]);
  const selection = useSelection(useMemo(() => shown.map((c) => c.id), [shown]));
  const bulk = useBulk(
    selection,
    NOUN,
    (o) => {
      setNotice(o.notice);
      setActionError(o.error);
    },
    () => queryClient.invalidateQueries({ queryKey: listKey }),
  );
  const chosen = shown.filter((c) => selection.has(c.id));
  const notSelf = (c: Container) => !isSelfContainer(host, c.id);
  const canStart = chosen.filter((c) => STOPPED_STATES.has(c.state));
  const canStop = chosen.filter((c) => (c.state === "running" || c.state === "restarting") && notSelf(c));
  const canRestart = chosen.filter((c) => c.state === "running");
  const canRemove = chosen.filter(notSelf);
  const act = (label: string, done: string, items: Container[], action: ContainerAction) =>
    bulk.run(label, done, items, (c) => c.name, (c) => api.post<void>(`${base}/${encodeURIComponent(c.id)}/${action}`));
  const busy = mutation.isPending || bulk.busy;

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
        <div className="rounded-lg border border-line bg-surface">
          <Yard boxes={boxes} hostId={hostId} />
        </div>
      )}

      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {actionError && <ErrorBanner onDismiss={() => setActionError(null)}>{actionError}</ErrorBanner>}
      {notice && <Notice>{notice}</Notice>}

      <BulkBar selection={selection} noun={NOUN} progress={bulk.progress}>
        <Button disabled={canStart.length === 0} onClick={() => act("Starting", "Started", canStart, "start")}>
          <Play aria-hidden="true" />
          Start
        </Button>
        <Button disabled={canStop.length === 0} onClick={() => act("Stopping", "Stopped", canStop, "stop")}>
          <Square aria-hidden="true" />
          Stop
        </Button>
        <Button disabled={canRestart.length === 0} onClick={() => act("Restarting", "Restarted", canRestart, "restart")}>
          <RotateCw aria-hidden="true" />
          Restart
        </Button>
        <Button variant="danger" disabled={canRemove.length === 0} onClick={() => setBulkRemove({ volumes: false })}>
          <Trash2 aria-hidden="true" />
          Remove
        </Button>
      </BulkBar>

      <section aria-labelledby="containers-list" className={panelClass}>
      <div className="flex min-h-14 items-center justify-between gap-3 border-b border-line px-5 py-3">
        <h3 id="containers-list" className="text-base font-semibold">
          All containers
        </h3>
        <span className="figures rounded-md border border-line px-2 text-xs leading-6 text-muted">
          {visible.length} {visible.length === 1 ? "result" : "results"}
        </span>
      </div>
      <div className="flex flex-wrap items-center gap-3 border-b border-line px-5 py-3.5">
        <SearchField
          label="Search containers"
          placeholder="Search name, image, project…"
          value={search}
          onChange={setSearch}
        />
        <FilterToggle
          checked={showStopped || stateFilter === "stopped"}
          disabled={!!stateFilter}
          onChange={(e) => setShowStopped(e.target.checked)}
        >
          Show stopped
        </FilterToggle>
        {projects.length > 1 && (
          <FilterSelect
            label="Stack"
            value={stackParam ?? ""}
            onChange={(v) => setParam("stack", v)}
            options={[
              { id: "", label: "All stacks" },
              ...projects.map(([name, count]) => ({ id: name || "-", label: name || "No stack", count })),
            ]}
          />
        )}
        <FilterSelect
          label="Health"
          value={health}
          onChange={(v) => setParam("health", v === "any" ? "" : v)}
          options={[
            { id: "any", label: "Any health" },
            { id: "healthy", label: "Healthy" },
            { id: "unhealthy", label: "Unhealthy" },
            { id: "none", label: "No health check" },
          ]}
        />
        <OutdatedFilter count={outdatedCount} />
        <Switch className="sm:ml-auto" checked={grouped} onChange={(e) => setGrouped(e.target.checked)}>
          Group by project
        </Switch>
      </div>

      <div className="relative overflow-x-auto">
        <table className={`${table.table} ${showUsage ? "min-w-[56rem]" : "min-w-[46rem]"}`}>
          <thead className={table.head}>
            <tr>
              <SelectAllCell selection={selection} noun="containers" disabled={bulk.busy} />
              <SortTh className={th} label="Container" k="name" sort={sort} onSort={onSort} />
              <SortTh className={th} label="State" k="state" sort={sort} onSort={onSort} />
              {showUsage && <SortTh className={th} label="CPU" k="cpu" sort={sort} onSort={onSort} right />}
              {showUsage && <SortTh className={th} label="Memory" k="memory" sort={sort} onSort={onSort} right />}
              <th className={th}>Ports</th>
              {!grouped && <th className={th}>Project</th>}
              <th className={`${th} text-right`}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {groups.map(([group, rows]) => (
              <Fragment key={group || "all"}>
                {grouped && (
                  <tr className="border-b border-line bg-surface-2/60">
                    <th scope="colgroup" colSpan={columns} className="px-5 py-2 text-left text-xs font-semibold">
                      <span className="inline-flex items-center gap-2">
                        <Layers aria-hidden="true" className="size-3.5 text-muted" />
                        <span className="text-sm">{group || "No project"}</span>
                        <span className="font-normal text-muted">
                          {rows.length} {rows.length === 1 ? "container" : "containers"}
                          {rows.some((c) => c.state !== "running") &&
                            `, ${rows.filter((c) => c.state === "running").length} running`}
                        </span>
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
                    <tr key={c.id} className={`group ${table.row} ${selection.has(c.id) ? "bg-accent-soft/50" : ""}`}>
                      <SelectCell selection={selection} id={c.id} name={c.name} />
                      <td className={cell}>
                        {/* The width limit sits on the blocks: a table cell ignores max-width. */}
                        <div className={`flex flex-wrap items-center gap-x-2 gap-y-0.5 ${nameWidth}`}>
                          <Link to={detail} className="font-semibold text-fg hover:text-accent hover:underline">
                            {c.name}
                          </Link>
                          {self && <Badge tone="idle">BoxShip</Badge>}
                          <UpdateBadge hostId={hostId} targets={update ? [update] : undefined} />
                        </div>
                        <div className={`truncate font-mono text-xs text-muted ${nameWidth}`} title={c.image}>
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
                      <td className={`${cell} whitespace-nowrap`}>
                        <div className="flex items-center gap-2">
                          <Badge tone={trouble.get(c.id)?.tone ?? stateTone(c.state)}>{sentenceCase(c.state)}</Badge>
                          {trouble.get(c.id)?.what === "Unhealthy" && <Badge tone="bad">Unhealthy</Badge>}
                          <span className="text-xs text-muted">{c.status}</span>
                        </div>
                      </td>
                      {showUsage && (
                        <td className={`${cell} text-right whitespace-nowrap tabular-nums`}>
                          {c.state === "running" ? formatPercent(usage.get(c.name)?.cpu) : <span className="text-muted">—</span>}
                        </td>
                      )}
                      {showUsage && (
                        <td className={`${cell} text-right whitespace-nowrap tabular-nums`}>
                          {c.state === "running" && usage.get(c.name)?.memUsed != null ? (
                            formatBytes(usage.get(c.name)!.memUsed!)
                          ) : (
                            <span className="text-muted">—</span>
                          )}
                        </td>
                      )}
                      <td className={cell}>
                        <PortList ports={c.ports} address={c.state === "running" ? linkAddress : ""} />
                      </td>
                      {!grouped && (
                        <td className={cell}>{c.composeProject || <span className="text-muted">—</span>}</td>
                      )}
                      <td className="py-1 pr-4 pl-2">
                        <div className="flex items-center justify-end gap-0.5">
                          {/* Quick actions show on the row in view (hover or keyboard); the menu is always there. */}
                          <div className="flex items-center gap-0.5 transition-opacity lg:opacity-0 lg:group-focus-within:opacity-100 lg:group-hover:opacity-100">
                          {inline.map((a) => {
                            const I = iconFor[a.action as keyof typeof iconFor];
                            return (
                              <IconButton
                                key={a.action}
                                label={a.label}
                                disabled={busy}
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
                          </div>
                          <RowMenu label={`More actions for ${c.name}`}>
                            {more.map((a) => (
                              <MenuButton
                                key={a.action}
                                danger={a.danger}
                                disabled={busy}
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
                                  disabled={busy}
                                  onClick={() =>
                                    setRemoveTarget({
                                      container: c,
                                      volumes: false,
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
              <TableMessage cols={columns} icon={<Box />}>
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
</TableMessage>
            )}
            {list.isPending && (
              <TableMessage cols={columns} loading />
            )}
          </tbody>
        </table>
      </div>
      </section>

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
          <p>
            {STOPPED_STATES.has(removeTarget.container.state)
              ? "The container is deleted and cannot be recovered."
              : "The container is stopped, then deleted. It cannot be recovered."}
          </p>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={removeTarget.volumes}
              onChange={(e) => setRemoveTarget({ ...removeTarget, volumes: e.target.checked })}
            />
            Also remove anonymous volumes
          </label>
        </ConfirmDialog>
      )}

      {bulkRemove && (
        <ConfirmDialog
          title={`Remove ${canRemove.length} ${canRemove.length === 1 ? "container" : "containers"}?`}
          confirmLabel="Remove"
          danger
          onCancel={() => setBulkRemove(null)}
          onConfirm={() => {
            const qs = removeQuery(bulkRemove.volumes);
            setBulkRemove(null);
            void bulk.run("Removing", "Removed", canRemove, (c) => c.name, (c) => api.del(`${base}/${encodeURIComponent(c.id)}${qs}`));
          }}
        >
          <p>These containers are deleted and cannot be recovered. Running ones are stopped first:</p>
          <p className="font-mono text-code break-all text-fg">{canRemove.map((c) => c.name).join(", ")}</p>
          {canRemove.length < chosen.length && <p>BoxShip's own container is left out.</p>}
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={bulkRemove.volumes}
              onChange={(e) => setBulkRemove({ ...bulkRemove, volumes: e.target.checked })}
            />
            Also remove anonymous volumes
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
