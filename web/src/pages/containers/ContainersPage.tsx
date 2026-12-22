import { Fragment, useMemo, useState, type ComponentType } from "react";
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
import { BulkBar, SelectAllCell, SelectCell, useBulk, useSelection } from "../../components/Selection";
import { OutdatedFilter } from "../../components/updates/OutdatedFilter";
import { UpdateBadge } from "../../components/updates/UpdateBadge";
import { Box, ChevronDown, HeartCrack, HeartPulse, Hourglass, Layers, Play, Plus, RotateCw, ScrollText, Square, SquareTerminal, Trash2, type LucideProps } from "lucide-react";
import { concerns } from "../../components/NeedsAttention";
import { Badge, Button, ButtonLink, ErrorBanner, FilterChip, FilterMenu, IconButton, IconLink, PageHeader, panelClass, SearchField, Switch, table, TableMessage, Notice, FilterToggle, FilterSelect, SortTh, sortRows, useSort, type Tone } from "../../components/ui";
import { yardBoxes } from "../../components/HostYard";
import { Yard } from "../../components/Yard";
import { formatPercent } from "../../components/charts/scale";
import { formatBytes, sentenceCase } from "../../format";
import { SELF_REFUSED, STOPPED_STATES, actionsFor, stateTone } from "./containerState";
import { hostLinkAddress } from "./portLink";
import { STATE_FILTERS, matchesState, HEALTHS, healthOf } from "./containerFilters";
import { PortList } from "./PortList";
import { ResourceIcon } from "../../components/ResourceIcon";

const REFRESH_MS = 5000;
const GROUPED_KEY = "boxship-containers-grouped";
const YARD_KEY = "boxship-containers-yard";
const NOUN = ["container", "containers"] as const;

function readGrouped(): boolean {
  try {
    return localStorage.getItem(GROUPED_KEY) !== "0";
  } catch {
    return true;
  }
}
/** Whether the project chart above the list is open or folded (default: the list comes first); remembered on this device. */
function useYardOpen(): [boolean, () => void] {
  const [open, setOpen] = useState(() => {
    try {
      return localStorage.getItem(YARD_KEY) === "1";
    } catch {
      return false;
    }
  });
  const toggle = () =>
    setOpen((o) => {
      try {
        localStorage.setItem(YARD_KEY, o ? "0" : "1");
      } catch {
        // storage blocked: the choice lasts until the page is left
      }
      return !o;
    });
  return [open, toggle];
}

const healthLook: Record<string, { label: string; tone: Tone; icon: ComponentType<LucideProps> }> = {
  healthy: { label: "Healthy", tone: "ok", icon: HeartPulse },
  unhealthy: { label: "Unhealthy", tone: "bad", icon: HeartCrack },
  starting: { label: "Starting", tone: "warn", icon: Hourglass },
};

type SortKey = "name" | "state" | "cpu" | "memory";

/** Row cells: tighter than the shared table so a host's containers fit on one screen. */
// Tight below 3xl, so that the menu at the end of each row is in view on a laptop.
const cell = "px-2.5 py-3 first:pl-5 3xl:px-3";
const th = "px-2.5 py-3 font-semibold whitespace-nowrap 3xl:px-3";
/** Room for the name and image, so the actions stay in view at a laptop width. */
const nameWidth = "max-w-[13rem] 3xl:max-w-[22rem]";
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
  const [outdatedOnly, setOutdatedOnly] = useOutdatedOnly();
  const [yardOpen, toggleYard] = useYardOpen();
  // Actions need the engine: they wait while the host is not connected.
  const offline = !!host && host.status !== "online";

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
  const columns = 7 + (showUsage ? 2 : 0) + (grouped ? 0 : 1);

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
  const busy = mutation.isPending || bulk.busy || offline;
  const clearParam = (key: string) =>
    setParams((p) => {
      const n = new URLSearchParams(p);
      n.delete(key);
      return n;
    });
  // The secondary filters that hide rows now; each shows as a chip.
  const activeFilters = (stack !== null ? 1 : 0) + (health !== "any" ? 1 : 0) + (outdatedOnly ? 1 : 0);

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
          <>
            {boxes.length > 0 && (
              <Button variant="ghost" aria-expanded={yardOpen} aria-controls="containers-yard" onClick={toggleYard}>
                <ChevronDown aria-hidden="true" className={`transition-transform ${yardOpen ? "rotate-180" : ""}`} />
                {yardOpen ? "Hide project chart" : "Show project chart"}
              </Button>
            )}
            {offline ? (
              <Button variant="primary" disabled title="The host is not connected">
                <Plus aria-hidden="true" />
                Create container
              </Button>
            ) : (
              <ButtonLink to={`${page}/new`} variant="primary">
                <Plus aria-hidden="true" />
                Create container
              </ButtonLink>
            )}
          </>
        }
      />

      {boxes.length > 0 && yardOpen && (
        <div id="containers-yard" className="rounded-lg border border-line bg-surface">
          <Yard boxes={boxes} hostId={hostId} />
        </div>
      )}

      {list.error && <ErrorBanner>{list.error.message}</ErrorBanner>}
      {actionError && <ErrorBanner onDismiss={() => setActionError(null)}>{actionError}</ErrorBanner>}
      {notice && <Notice>{notice}</Notice>}

      <BulkBar selection={selection} noun={NOUN} progress={bulk.progress}>
        <Button disabled={offline || canStart.length === 0} onClick={() => act("Starting", "Started", canStart, "start")}>
          <Play aria-hidden="true" />
          Start
        </Button>
        <Button disabled={offline || canStop.length === 0} onClick={() => act("Stopping", "Stopped", canStop, "stop")}>
          <Square aria-hidden="true" />
          Stop
        </Button>
        <Button disabled={offline || canRestart.length === 0} onClick={() => act("Restarting", "Restarted", canRestart, "restart")}>
          <RotateCw aria-hidden="true" />
          Restart
        </Button>
        <Button variant="danger" disabled={offline || canRemove.length === 0} onClick={() => setBulkRemove({ volumes: false })}>
          <Trash2 aria-hidden="true" />
          Remove
        </Button>
      </BulkBar>

      <section aria-labelledby="containers-list" className={panelClass}>
      <div className="flex flex-wrap items-center gap-3 border-b border-line px-5 py-3">
        <h3 id="containers-list" className="text-base font-semibold">
          Inventory
        </h3>
        <span className="figures rounded-md border border-line px-2 text-xs leading-6 text-muted">
          {visible.length} {visible.length === 1 ? "result" : "results"}
        </span>
        <div className="flex w-full flex-wrap items-center gap-2 sm:ml-auto sm:w-auto">
          <SearchField
            label="Search containers"
            placeholder="Search name, image, project…"
            value={search}
            onChange={setSearch}
            className="w-full sm:w-72"
          />
          <FilterToggle
            checked={showStopped || stateFilter === "stopped"}
            disabled={!!stateFilter}
            onChange={(e) => setShowStopped(e.target.checked)}
          >
            Show stopped
          </FilterToggle>
          <FilterMenu active={activeFilters}>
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
            <Switch checked={grouped} onChange={(e) => setGrouped(e.target.checked)}>
              Group by project
            </Switch>
          </FilterMenu>
        </div>
      </div>
      {(stateFilter || stack !== null || health !== "any" || outdatedOnly || search) && (
        <div className="flex flex-wrap items-center gap-2 border-b border-line px-5 py-2.5" aria-label="Active filters" role="group">
          {search && (
            <FilterChip clearLabel="Clear search" onClear={() => setSearch("")}>
              “{search}”
            </FilterChip>
          )}
          {stateFilter && (
            <FilterChip clearLabel="Clear state filter" onClear={() => clearParam("state")}>
              {sentenceCase(stateFilter)} only
            </FilterChip>
          )}
          {stack !== null && (
            <FilterChip clearLabel="Clear stack filter" onClear={() => clearParam("stack")}>
              Stack: {stack || "No stack"}
            </FilterChip>
          )}
          {health !== "any" && (
            <FilterChip clearLabel="Clear health filter" onClear={() => clearParam("health")}>
              Health: {health === "none" ? "no health check" : health}
            </FilterChip>
          )}
          {outdatedOnly && (
            <FilterChip clearLabel="Clear outdated filter" onClear={() => setOutdatedOnly(false)}>
              Only outdated
            </FilterChip>
          )}
        </div>
      )}

      <div className="relative overflow-x-auto">
        <table className={`${table.table} ${showUsage ? "min-w-[62rem]" : "min-w-[54rem]"}`}>
          <thead className={table.head}>
            <tr>
              <SelectAllCell selection={selection} noun="containers" disabled={bulk.busy} />
              <SortTh className={th} label="Container" k="name" sort={sort} onSort={onSort} />
              <SortTh className={th} label="State" k="state" sort={sort} onSort={onSort} />
              <th className={th}>Health</th>
              <th className={th}>Image</th>
              <th className={th}>Published ports</th>
              {showUsage && <SortTh className={th} label="CPU" k="cpu" sort={sort} onSort={onSort} right />}
              {showUsage && <SortTh className={th} label="Memory" k="memory" sort={sort} onSort={onSort} right />}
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
                        <div className="flex items-center gap-2.5">
                          <ResourceIcon kind="container" size="sm" />
                          <div className={`flex flex-wrap items-center gap-x-2 gap-y-0.5 ${nameWidth}`}>
                            <Link to={detail} className="font-semibold whitespace-nowrap text-fg hover:text-accent hover:underline">
                              {c.name}
                            </Link>
                            {self && <Badge tone="idle">BoxShip</Badge>}
                            <UpdateBadge hostId={hostId} targets={update ? [update] : undefined} />
                          </div>
                        </div>
                      </td>
                      <td className={`${cell} whitespace-nowrap`}>
                        <Badge tone={trouble.get(c.id) && trouble.get(c.id)?.what !== "Unhealthy" ? trouble.get(c.id)!.tone : stateTone(c.state)}>
                          {sentenceCase(c.state)}
                        </Badge>
                        <div className="text-xs text-muted">{c.status.replace(/ \((un)?healthy\)| \(health: starting\)/, "")}</div>
                      </td>
                      <td className={`${cell} whitespace-nowrap`}>
                        {healthLook[healthOf(c)] ? (
                          <Badge chip tone={healthLook[healthOf(c)].tone} icon={healthLook[healthOf(c)].icon}>
                            {healthLook[healthOf(c)].label}
                          </Badge>
                        ) : (
                          <span className="text-muted" title="No health check">
                            <span aria-hidden="true">—</span>
                            <span className="sr-only">No health check</span>
                          </span>
                        )}
                      </td>
                      <td className={cell}>
                        <div className="max-w-[9.5rem] truncate font-mono text-code text-muted min-[90rem]:max-w-[11rem] 3xl:max-w-[24rem]" title={c.image}>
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
                      <td className={cell}>
                        <PortList ports={c.ports.filter((p) => p.public)} address={c.state === "running" ? linkAddress : ""} />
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
                      {!grouped && (
                        <td className={cell}>{c.composeProject || <span className="text-muted">—</span>}</td>
                      )}
                      <td className="py-1 pr-4 pl-2">
                        <div className="relative flex items-center justify-end gap-0.5">
                          {/* Quick actions show on the row in view (hover or keyboard); the menu is always there.
                              Between lg and 3xl they float over the row, so they take no width while hidden. */}
                          <div className="flex items-center gap-0.5 transition-opacity lg:pointer-events-none lg:opacity-0 lg:group-focus-within:pointer-events-auto lg:group-focus-within:opacity-100 lg:group-hover:pointer-events-auto lg:group-hover:opacity-100 lg:max-3xl:absolute lg:max-3xl:right-full lg:max-3xl:rounded-md lg:max-3xl:border lg:max-3xl:border-line lg:max-3xl:bg-surface">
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
                          <IconButton label="Logs" disabled={offline} onClick={() => setLogsFor(c)}>
                            <ScrollText aria-hidden="true" />
                          </IconButton>
                          {!offline && (
                            <IconLink to={`${detail}?tab=console`} label="Console">
                              <SquareTerminal aria-hidden="true" />
                            </IconLink>
                          )}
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
                            {!self && !offline && <MenuLink to={`${detail}/edit`}>Edit</MenuLink>}
                            {!offline && <MenuLink to={`${detail}/duplicate`}>Duplicate</MenuLink>}
                            <MenuButton disabled={offline} onClick={() => setRenameFor(c)}>
                              Rename
                            </MenuButton>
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
